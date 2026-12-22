package storage

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/id"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

const maxVolumeNameLength = 100

// AdminRepository keeps the volumes.
type AdminRepository interface {
	ListVolumes(ctx context.Context) ([]storagedomain.Volume, error)
	SaveVolumes(ctx context.Context, volumes ...storagedomain.Volume) error
	CountObjectsOnVolume(ctx context.Context, volumeID string) (files, bytes int64, err error)
}

// AdminPool is the storage pool as volume administration needs it.
type AdminPool interface {
	Load(ctx context.Context) error
	Volumes() []storagedomain.VolumeStatus
	MainRoot() string
	InspectFolder(folder string) storagedomain.FolderInfo
	MarkFolder(folder, volumeID string) error
	SameDevice(first, second string) bool
	HasStoredFiles(ctx context.Context, volumeID string) (bool, error)
}

// Waker starts draining at once.
type Waker interface{ Wake() }

// API is what the HTTP layer asks of storage administration.
type API interface {
	Snapshot(ctx context.Context, requester identity.Requester) (SnapshotDTO, error)
	History(ctx context.Context, requester identity.Requester, days int) ([]HistoryPoint, error)
	AddVolume(ctx context.Context, requester identity.Requester, input VolumeInput) (SnapshotDTO, error)
	UpdateVolume(ctx context.Context, requester identity.Requester, id string, input VolumeInput) (SnapshotDTO, error)
	DrainVolume(ctx context.Context, requester identity.Requester, id string) (SnapshotDTO, error)
	UndrainVolume(ctx context.Context, requester identity.Requester, id string) (SnapshotDTO, error)
	RemoveVolume(ctx context.Context, requester identity.Requester, id string) (SnapshotDTO, error)
	// Duplicates lists the discs stored twice; MergeDuplicates keeps one copy of each.
	Duplicates(ctx context.Context, requester identity.Requester) (DuplicatesDTO, error)
	MergeDuplicates(ctx context.Context, requester identity.Requester) (MergedDTO, error)
}

// VolumeInput is a volume as an administrator writes it. In an update, a field left out keeps
// its value; a path cannot be changed.
type VolumeInput struct {
	Name     *string `json:"name"`
	Path     *string `json:"path"`
	Reserve  *int64  `json:"reserve_bytes"`
	Position *int    `json:"position"`
}

// Admin lets administrators see the storage and add, reorder, drain and remove volumes.
type Admin struct {
	repository AdminRepository
	pool       AdminPool
	usage      *Usage
	drains     Waker
	events     audit.Recorder
	now        func() time.Time
	// protected are folders no volume may be in or contain, such as the database's.
	protected  []string
	duplicates Duplicates
}

// NewAdmin administers pool's volumes, kept in repository.
func NewAdmin(repository AdminRepository, pool AdminPool, usage *Usage, drains Waker) *Admin {
	return &Admin{repository: repository, pool: pool, usage: usage, drains: drains, events: audit.Nop, now: time.Now}
}

// WithAudit records changes with recorder.
func (admin *Admin) WithAudit(recorder audit.Recorder) *Admin {
	admin.events = audit.OrNop(recorder)
	return admin
}

// Protecting refuses volumes inside, or containing, any of folders.
func (admin *Admin) Protecting(folders ...string) *Admin {
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		// The filesystem's root contains every folder; protecting it would refuse them all.
		if absolute, err := filepath.Abs(folder); err == nil && filepath.Dir(absolute) != absolute {
			admin.protected = append(admin.protected, absolute)
		}
	}
	return admin
}

func requireAdmin(requester identity.Requester) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	return nil
}

// Snapshot returns the storage as it is now.
func (admin *Admin) Snapshot(ctx context.Context, requester identity.Requester) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	return admin.usage.Snapshot(ctx)
}

// History returns the usage of the last days days.
func (admin *Admin) History(ctx context.Context, requester identity.Requester, days int) ([]HistoryPoint, error) {
	if err := requireAdmin(requester); err != nil {
		return nil, err
	}
	return admin.usage.History(ctx, days)
}

// current returns the volumes that are not retired, in order, and every volume by id.
func (admin *Admin) current(ctx context.Context) ([]storagedomain.Volume, map[string]storagedomain.Volume, error) {
	volumes, err := admin.repository.ListVolumes(ctx)
	if err != nil {
		return nil, nil, err
	}
	var live []storagedomain.Volume
	byID := make(map[string]storagedomain.Volume, len(volumes))
	for _, volume := range volumes {
		byID[volume.ID] = volume
		if volume.State != storagedomain.StateRetired {
			live = append(live, volume)
		}
	}
	return live, byID, nil
}

func validName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxVolumeNameLength {
		return "", fault.Validation(fmt.Sprintf("name must be 1 to %d characters", maxVolumeNameLength))
	}
	return name, nil
}

func validReserve(reserve int64) error {
	if reserve < 0 || reserve > storagedomain.MaxReserve {
		return fault.Validation("reserve_bytes must be between 0 and 1 TB")
	}
	return nil
}

// nested reports whether one folder is inside the other, or they are the same.
func nested(first, second string) bool {
	inside := func(child, parent string) bool {
		relative, err := filepath.Rel(parent, child)
		return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
	}
	return inside(first, second) || inside(second, first)
}

// resolved returns folder with symbolic links followed, or as it is when they cannot be.
func resolved(folder string) string {
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		return real
	}
	return folder
}

// AddVolume adds a folder (another disk, or a mounted network share) as the last volume. A
// folder that was a volume of this installation before comes back as that volume.
func (admin *Admin) AddVolume(ctx context.Context, requester identity.Requester, input VolumeInput) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	if input.Name == nil || input.Path == nil {
		return SnapshotDTO{}, fault.Validation("name and path are required")
	}
	name, err := validName(*input.Name)
	if err != nil {
		return SnapshotDTO{}, err
	}
	reserve := storagedomain.DefaultReserve
	if input.Reserve != nil {
		reserve = *input.Reserve
	}
	if err := validReserve(reserve); err != nil {
		return SnapshotDTO{}, err
	}
	path := strings.TrimSpace(*input.Path)
	if !filepath.IsAbs(path) {
		return SnapshotDTO{}, fault.Validation("path must be an absolute folder path, such as /mnt/games")
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return SnapshotDTO{}, fault.Validation("path cannot be the root of the filesystem")
	}
	live, byID, err := admin.current(ctx)
	if err != nil {
		return SnapshotDTO{}, err
	}
	if len(live) >= storagedomain.MaxVolumes {
		return SnapshotDTO{}, fault.ConflictBecause(fmt.Sprintf("there can be at most %d storage volumes", storagedomain.MaxVolumes))
	}
	real := resolved(path)
	for _, status := range admin.pool.Volumes() {
		if nested(real, resolved(status.Root)) {
			return SnapshotDTO{}, fault.Validation(fmt.Sprintf("path is inside, or contains, the storage %q", status.Volume.Name))
		}
	}
	for _, folder := range admin.protected {
		if nested(real, resolved(folder)) {
			return SnapshotDTO{}, fault.Validation("path is inside, or contains, the folder holding the database")
		}
	}
	folder := admin.pool.InspectFolder(path)
	switch {
	case !folder.Exists || !folder.Folder:
		return SnapshotDTO{}, fault.Validation("path must be an existing folder; mount the disk or share first")
	case !folder.Writable:
		return SnapshotDTO{}, fault.Validation("Retroxide cannot write to that folder")
	case folder.UnreadableMarker:
		return SnapshotDTO{}, fault.Validation("the folder holds a storage marker that cannot be read")
	}
	volume := storagedomain.Volume{Name: name, Path: path, State: storagedomain.StateActive, Reserve: reserve, CreatedAt: admin.now(), UpdatedAt: admin.now()}
	if folder.Marker != "" {
		previous, known := byID[folder.Marker]
		switch {
		case !known:
			return SnapshotDTO{}, fault.Validation("the folder is storage of another Retroxide server")
		case previous.State != storagedomain.StateRetired:
			return SnapshotDTO{}, fault.ConflictBecause(fmt.Sprintf("the folder is already the storage %q", previous.Name))
		}
		// A volume removed earlier comes back, with the files it still holds.
		volume.ID, volume.CreatedAt = previous.ID, previous.CreatedAt
	} else if !folder.Empty {
		return SnapshotDTO{}, fault.Validation("the folder must be empty")
	}
	for _, status := range admin.pool.Volumes() {
		if admin.pool.SameDevice(path, status.Root) {
			return SnapshotDTO{}, fault.Validation(fmt.Sprintf("the folder is on the same disk as the storage %q, so it adds no space", status.Volume.Name))
		}
	}
	if volume.ID == "" {
		if volume.ID, err = id.New("vol"); err != nil {
			return SnapshotDTO{}, fault.Internal(err)
		}
		if err := admin.pool.MarkFolder(path, volume.ID); err != nil {
			return SnapshotDTO{}, fault.Validation("the folder could not be marked as storage: " + err.Error())
		}
	}
	volume.Position = len(live)
	if err := admin.repository.SaveVolumes(ctx, volume); err != nil {
		return SnapshotDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionStorageVolumeAdded, volume, map[string]any{"path": path, "reserve_bytes": reserve})
	return admin.reloaded(ctx)
}

// UpdateVolume renames a volume, changes its reserve, or moves it in the placement order.
func (admin *Admin) UpdateVolume(ctx context.Context, requester identity.Requester, volumeID string, input VolumeInput) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	if input.Path != nil {
		return SnapshotDTO{}, fault.Validation("a volume's path cannot be changed; add the new folder as a volume and drain this one")
	}
	live, _, err := admin.current(ctx)
	if err != nil {
		return SnapshotDTO{}, err
	}
	index := -1
	for position, volume := range live {
		if volume.ID == volumeID {
			index = position
		}
	}
	if index < 0 {
		return SnapshotDTO{}, fault.NotFound()
	}
	volume := live[index]
	var changed []string
	if input.Name != nil {
		name, err := validName(*input.Name)
		if err != nil {
			return SnapshotDTO{}, err
		}
		if name != volume.Name {
			volume.Name, changed = name, append(changed, "name")
		}
	}
	if input.Reserve != nil {
		if err := validReserve(*input.Reserve); err != nil {
			return SnapshotDTO{}, err
		}
		if *input.Reserve != volume.Reserve {
			volume.Reserve, changed = *input.Reserve, append(changed, "reserve")
		}
	}
	volume.UpdatedAt = admin.now()
	live[index] = volume
	if input.Position != nil && *input.Position != index {
		target := min(max(*input.Position, 0), len(live)-1)
		moved := append(live[:index:index], live[index+1:]...)
		live = append(moved[:target:target], append([]storagedomain.Volume{volume}, moved[target:]...)...)
		changed = append(changed, "position")
	}
	if len(changed) == 0 {
		return admin.usage.Snapshot(ctx)
	}
	for position := range live {
		live[position].Position = position
	}
	if err := admin.repository.SaveVolumes(ctx, live...); err != nil {
		return SnapshotDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionStorageVolumeUpdated, volume, map[string]any{"changed": changed})
	return admin.reloaded(ctx)
}

// find returns the volume with id, unless it is retired.
func (admin *Admin) find(ctx context.Context, volumeID string) (storagedomain.Volume, []storagedomain.Volume, error) {
	live, _, err := admin.current(ctx)
	if err != nil {
		return storagedomain.Volume{}, nil, err
	}
	for _, volume := range live {
		if volume.ID == volumeID {
			return volume, live, nil
		}
	}
	return storagedomain.Volume{}, nil, fault.NotFound()
}

// DrainVolume stops new files going to a volume and moves its files to the others.
func (admin *Admin) DrainVolume(ctx context.Context, requester identity.Requester, volumeID string) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	volume, _, err := admin.find(ctx, volumeID)
	if err != nil {
		return SnapshotDTO{}, err
	}
	if volume.State == storagedomain.StateDraining {
		return admin.usage.Snapshot(ctx)
	}
	others := false
	for _, status := range admin.pool.Volumes() {
		if status.Volume.ID != volumeID && status.Volume.State == storagedomain.StateActive && status.Health.Online {
			others = true
		}
	}
	if !others {
		return SnapshotDTO{}, fault.ConflictBecause("another storage must be online and taking files before this one can be drained")
	}
	volume.State, volume.UpdatedAt = storagedomain.StateDraining, admin.now()
	if err := admin.repository.SaveVolumes(ctx, volume); err != nil {
		return SnapshotDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionStorageDrainStarted, volume, nil)
	snapshot, err := admin.reloaded(ctx)
	if admin.drains != nil {
		admin.drains.Wake()
	}
	return snapshot, err
}

// UndrainVolume lets a draining volume take new files again; files already moved stay where
// they are.
func (admin *Admin) UndrainVolume(ctx context.Context, requester identity.Requester, volumeID string) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	volume, _, err := admin.find(ctx, volumeID)
	if err != nil {
		return SnapshotDTO{}, err
	}
	if volume.State != storagedomain.StateDraining {
		return admin.usage.Snapshot(ctx)
	}
	volume.State, volume.UpdatedAt = storagedomain.StateActive, admin.now()
	if err := admin.repository.SaveVolumes(ctx, volume); err != nil {
		return SnapshotDTO{}, err
	}
	admin.record(ctx, requester, auditdomain.ActionStorageDrainStopped, volume, nil)
	snapshot, err := admin.reloaded(ctx)
	if admin.drains != nil {
		admin.drains.Wake() // so the drain's progress is forgotten
	}
	return snapshot, err
}

// RemoveVolume removes an empty volume. Its folder keeps its marker, so it can be added back.
func (admin *Admin) RemoveVolume(ctx context.Context, requester identity.Requester, volumeID string) (SnapshotDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return SnapshotDTO{}, err
	}
	volume, live, err := admin.find(ctx, volumeID)
	if err != nil {
		return SnapshotDTO{}, err
	}
	if volume.Main() {
		return SnapshotDTO{}, fault.ConflictBecause("the main storage cannot be removed")
	}
	var online bool
	for _, status := range admin.pool.Volumes() {
		if status.Volume.ID == volumeID {
			online = status.Health.Online
		}
	}
	if !online {
		return SnapshotDTO{}, fault.ConflictBecause("the storage is offline, so it cannot be checked for files; bring it back online first")
	}
	files, _, err := admin.repository.CountObjectsOnVolume(ctx, volumeID)
	if err != nil {
		return SnapshotDTO{}, err
	}
	held, err := admin.pool.HasStoredFiles(ctx, volumeID)
	if err != nil {
		return SnapshotDTO{}, err
	}
	if files > 0 || held {
		return SnapshotDTO{}, fault.ConflictBecause("the storage still holds files; drain it first")
	}
	volume.State, volume.UpdatedAt = storagedomain.StateRetired, admin.now()
	var renumbered []storagedomain.Volume
	for _, other := range live {
		if other.ID != volumeID {
			other.Position = len(renumbered)
			renumbered = append(renumbered, other)
		}
	}
	if err := admin.repository.SaveVolumes(ctx, append(renumbered, volume)...); err != nil {
		return SnapshotDTO{}, err
	}
	admin.usage.Forget(volumeID)
	admin.record(ctx, requester, auditdomain.ActionStorageVolumeRemoved, volume, map[string]any{"path": volume.Path})
	return admin.reloaded(ctx)
}

// reloaded has the pool read the volumes again and returns the storage as it is now.
func (admin *Admin) reloaded(ctx context.Context) (SnapshotDTO, error) {
	if err := admin.pool.Load(ctx); err != nil {
		return SnapshotDTO{}, err
	}
	return admin.usage.Snapshot(ctx)
}

func (admin *Admin) record(ctx context.Context, requester identity.Requester, action string, volume storagedomain.Volume, extra map[string]any) {
	details := map[string]any{"name": volume.Name, "state": string(volume.State)}
	maps.Copy(details, extra)
	admin.events.Record(ctx, audit.By(requester, auditdomain.Event{
		Action: action, TargetType: auditdomain.TargetStorage, TargetID: volume.ID, TargetName: volume.Name, Details: details,
	}))
}

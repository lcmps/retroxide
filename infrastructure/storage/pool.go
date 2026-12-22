package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/application/uploads"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// HealthCheckInterval is how often every volume's health is checked.
const HealthCheckInterval = time.Minute

// healthCheckTimeout bounds how long one volume's check is waited for. A volume whose check
// takes longer counts as offline, so one stuck share holds up neither the other volumes' checks
// nor whoever asked for them.
var healthCheckTimeout = 15 * time.Second

// Placements records which volume holds each stored file that is not on the main volume.
type Placements interface {
	ListVolumes(ctx context.Context) ([]storagedomain.Volume, error)
	PlaceObject(ctx context.Context, key, volumeID string, size int64) error
	FindObjectVolume(ctx context.Context, key string) (*storagedomain.Placement, error)
	DeleteObject(ctx context.Context, key string) error
	MarkPendingDelete(ctx context.Context, key, volumeID string) error
}

// VolumeStatus is a volume with what its last health check found.
type VolumeStatus = storagedomain.VolumeStatus

// HealthChange is called when a volume goes offline or comes back.
type HealthChange func(ctx context.Context, volume storagedomain.Volume, health storagedomain.Health)

type member struct {
	volume storagedomain.Volume
	root   string
	files  *Filesystem
	health storagedomain.Health
}

// Pool keeps stored files across volumes: the main storage folder and any disks or mounted
// shares added to it. It offers everything a single Filesystem does. A file is written to the
// first active, online volume with room for it, and is staged on that volume, so committing it
// stays a rename. Files not on the main volume are recorded in Placements; with only the main
// volume, the pool never asks the database where a file is.
type Pool struct {
	mainRoot   string
	placements Placements
	logger     *slog.Logger
	onHealth   HealthChange
	now        func() time.Time
	// checkVolume is CheckVolume; tests replace it.
	checkVolume func(folder, volumeID string, now time.Time) storagedomain.Health

	// checking holds the volumes whose check is still running, so a stuck one is not checked
	// again, adding a goroutine each round, until that check returns.
	checksMu sync.Mutex
	checking map[string]bool

	mu      sync.RWMutex
	members []*member // every volume that is not retired, in placement order
	byID    map[string]*member

	// moving is held while a file changes volume, and by anything that deletes a copy of a file
	// because another copy exists, so the two never race.
	moving sync.Mutex
	// afterMoveStep, set by tests, is called after each step of a move and may stop it there.
	afterMoveStep func(step string) error

	changesMu sync.Mutex
	// changes counts, by volume, the files stored on or removed from it.
	changes map[string]uint64
}

// NewPool returns a pool holding only the main volume at mainRoot until Load reads the others.
// Placements may be nil, which keeps the pool to the main volume.
func NewPool(mainRoot string, placements Placements, logger *slog.Logger) *Pool {
	if logger == nil {
		logger = slog.Default()
	}
	pool := &Pool{
		mainRoot: filepath.Clean(mainRoot), placements: placements, logger: logger, now: time.Now,
		checkVolume: CheckVolume, checking: map[string]bool{}, changes: map[string]uint64{},
	}
	main := pool.newMember(storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", State: storagedomain.StateActive})
	main.health = pool.check(context.Background(), main)
	pool.members, pool.byID = []*member{main}, map[string]*member{main.volume.ID: main}
	return pool
}

// OnHealthChange calls change whenever a volume goes offline or comes back.
func (pool *Pool) OnHealthChange(change HealthChange) *Pool {
	pool.onHealth = change
	return pool
}

func (pool *Pool) newMember(volume storagedomain.Volume) *member {
	root := filepath.Clean(volume.Path)
	if volume.Main() {
		root = pool.mainRoot
	}
	return &member{volume: volume, root: root, files: New(root)}
}

// Load reads the volumes from the database and checks each one. Volumes already known keep
// their last health until this check replaces it.
func (pool *Pool) Load(ctx context.Context) error {
	if pool.placements == nil {
		return nil
	}
	volumes, err := pool.placements.ListVolumes(ctx)
	if err != nil {
		return err
	}
	var members []*member
	byID := map[string]*member{}
	for _, volume := range volumes {
		if volume.State == storagedomain.StateRetired {
			continue
		}
		next := pool.newMember(volume)
		members = append(members, next)
		byID[volume.ID] = next
	}
	if byID[storagedomain.MainVolumeID] == nil {
		// The main volume always exists, even before the migration that records it.
		main := pool.newMember(storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", State: storagedomain.StateActive})
		members = append([]*member{main}, members...)
		byID[main.volume.ID] = main
	}
	for index, health := range pool.checkAll(ctx, members) {
		members[index].health = health
	}
	pool.mu.Lock()
	previous := pool.byID
	pool.members, pool.byID = members, byID
	pool.mu.Unlock()
	for _, current := range members {
		if before, ok := previous[current.volume.ID]; ok {
			pool.reportChange(ctx, current.volume, before.health, current.health)
		} else if !current.health.Online {
			pool.reportChange(ctx, current.volume, storagedomain.Health{Online: true}, current.health)
		}
	}
	return nil
}

// Main is the main volume's filesystem, for work only it does, such as relocating files
// recorded by earlier versions.
func (pool *Pool) Main() *Filesystem {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	return pool.byID[storagedomain.MainVolumeID].files
}

// MainRoot is the main volume's folder.

// Volumes returns every volume that is not retired, in placement order, with its health.
func (pool *Pool) Volumes() []VolumeStatus {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	statuses := make([]VolumeStatus, len(pool.members))
	for index, current := range pool.members {
		statuses[index] = VolumeStatus{Volume: current.volume, Health: current.health, Root: current.root}
	}
	return statuses
}

// Volume returns the volume with id and its health.
func (pool *Pool) Volume(id string) (VolumeStatus, bool) {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	current, ok := pool.byID[id]
	if !ok {
		return VolumeStatus{}, false
	}
	return VolumeStatus{Volume: current.volume, Health: current.health, Root: current.root}, true
}

// CheckHealth checks every volume now and reports those that went offline or came back.
func (pool *Pool) CheckHealth(ctx context.Context) {
	pool.mu.RLock()
	members := append([]*member(nil), pool.members...)
	pool.mu.RUnlock()
	for index, health := range pool.checkAll(ctx, members) {
		current := members[index]
		pool.mu.Lock()
		before := current.health
		current.health = health
		pool.mu.Unlock()
		pool.reportChange(ctx, current.volume, before, health)
	}
}

func (pool *Pool) reportChange(ctx context.Context, volume storagedomain.Volume, before, after storagedomain.Health) {
	if before.Online == after.Online {
		return
	}
	if after.Online {
		pool.logger.InfoContext(ctx, "storage volume is back online", "volume", volume.ID, "name", volume.Name)
	} else {
		pool.logger.WarnContext(ctx, "storage volume is offline", "volume", volume.ID, "name", volume.Name, "reason", after.Reason)
	}
	if pool.onHealth != nil {
		pool.onHealth(ctx, volume, after)
	}
}

// checkAll checks members at the same time, so the round takes as long as the slowest check, at
// most healthCheckTimeout, rather than all of them in turn.
func (pool *Pool) checkAll(ctx context.Context, members []*member) []storagedomain.Health {
	healths := make([]storagedomain.Health, len(members))
	var checks sync.WaitGroup
	for index, current := range members {
		checks.Go(func() { healths[index] = pool.check(ctx, current) })
	}
	checks.Wait()
	return healths
}

// check checks one volume, waiting at most healthCheckTimeout. A check that has not returned is
// left running; until it does, the volume counts as unresponsive and is not checked again.
func (pool *Pool) check(ctx context.Context, current *member) storagedomain.Health {
	id := current.volume.ID
	unresponsive := storagedomain.Health{CheckedAt: pool.now(), Reason: storagedomain.ReasonUnresponsive}
	pool.checksMu.Lock()
	if pool.checking[id] {
		pool.checksMu.Unlock()
		return unresponsive
	}
	pool.checking[id] = true
	pool.checksMu.Unlock()
	result := make(chan storagedomain.Health, 1)
	go func() {
		health := pool.checkVolume(current.root, id, pool.now())
		pool.checksMu.Lock()
		delete(pool.checking, id)
		pool.checksMu.Unlock()
		result <- health
	}()
	timer := time.NewTimer(healthCheckTimeout)
	defer timer.Stop()
	select {
	case health := <-result:
		return health
	case <-timer.C:
		pool.logger.WarnContext(ctx, "storage volume did not answer its check in time", "volume", id, "folder", current.root, "timeout", healthCheckTimeout)
		return unresponsive
	}
}

// RunHealthChecks checks every volume every HealthCheckInterval until ctx ends.
func (pool *Pool) RunHealthChecks(ctx context.Context) {
	ticker := time.NewTicker(HealthCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pool.CheckHealth(ctx)
		}
	}
}

// markFailed re-checks a volume at once after an operation on it failed, so a share that just
// came unmounted stops taking files without waiting for the next round.
func (pool *Pool) markFailed(ctx context.Context, current *member, err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, os.ErrNotExist) {
		return
	}
	health := pool.check(ctx, current)
	pool.mu.Lock()
	before := current.health
	current.health = health
	pool.mu.Unlock()
	pool.reportChange(ctx, current.volume, before, health)
}

// extras reports whether any volume besides the main one exists; without one, every file is on
// the main volume and the database need not be asked.
func (pool *Pool) extras() bool {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	return len(pool.members) > 1 && pool.placements != nil
}

// choose returns the volume a new file of size bytes goes to: the first active, online volume
// whose room covers it. A size of 0 (unknown) goes to the active volume with the most room.
// When no volume's space can be measured, the main volume is used, as before volumes existed.
func (pool *Pool) choose(size int64) (*member, error) {
	// Free space changes with every file written, so it is measured now rather than taken from
	// the last check, and outside the lock: a hung network share must not hold up the others.
	pool.mu.RLock()
	members := append([]*member(nil), pool.members...)
	main := pool.byID[storagedomain.MainVolumeID]
	pool.mu.RUnlock()
	type candidate struct {
		member *member
		room   int64
	}
	var candidates []candidate
	for _, current := range members {
		pool.mu.RLock()
		usable := current.volume.State == storagedomain.StateActive && current.health.Online
		pool.mu.RUnlock()
		if !usable {
			continue
		}
		total, free, ok := diskSpace(current.root)
		if !ok {
			continue
		}
		pool.mu.Lock()
		current.health.Total, current.health.Free, current.health.Measured = total, free, true
		room := current.health.Room(current.volume.EffectiveReserve())
		pool.mu.Unlock()
		candidates = append(candidates, candidate{member: current, room: room})
	}
	if len(candidates) == 0 {
		// No volume's space can be measured: keep to the main volume, as before volumes existed.
		if main != nil && main.health.Online {
			return main, nil
		}
		return nil, fault.InsufficientStorage()
	}
	var best *candidate
	for index := range candidates {
		current := &candidates[index]
		if size > 0 && current.room >= size {
			return current.member, nil
		}
		if size <= 0 && current.room > 0 && (best == nil || current.room > best.room) {
			best = current
		}
	}
	if best != nil {
		return best.member, nil
	}
	return nil, fault.InsufficientStorage()
}

// HasRoomFor reports whether size more bytes fit on some active, online volume while keeping
// its reserve free. It answers true when no volume's free space can be measured.
func (pool *Pool) HasRoomFor(size int64) bool {
	_, err := pool.choose(max(size, 1))
	return err == nil
}

// FreeSpace returns the bytes free on the main volume's disk, or false when unknown.
func (pool *Pool) FreeSpace() (int64, bool) {
	return freeSpace(pool.mainRoot)
}

// RoomForNewFiles returns how many bytes new files may take across every active, online
// volume, beyond their reserves, or false when no volume's space can be measured.
func (pool *Pool) RoomForNewFiles() (int64, bool) {
	var room int64
	measured := false
	for _, status := range pool.Volumes() {
		if status.Volume.State != storagedomain.StateActive || !status.Health.Online {
			continue
		}
		total, free, ok := diskSpace(status.Root)
		if !ok {
			continue
		}
		status.Health.Total, status.Health.Free, status.Health.Measured = total, free, true
		measured = true
		room += status.Room()
	}
	return room, measured
}

// locate finds the volume holding key. A key recorded on a volume is looked for there first,
// then on the main volume, then on every other online volume; a file found somewhere it is not
// recorded has its record repaired. A file that may be on an offline volume is reported as
// offline, never as missing.
func (pool *Pool) locate(ctx context.Context, key string) (*member, error) {
	pool.mu.RLock()
	main := pool.byID[storagedomain.MainVolumeID]
	pool.mu.RUnlock()
	if !isKey(key) || !pool.extras() {
		return main, nil
	}
	placement, err := pool.placements.FindObjectVolume(ctx, key)
	if err != nil {
		return nil, err
	}
	pool.mu.RLock()
	members := append([]*member(nil), pool.members...)
	var recorded *member
	if placement != nil {
		recorded = pool.byID[placement.VolumeID]
	}
	pool.mu.RUnlock()
	if recorded != nil {
		if !recorded.health.Online {
			return nil, fault.StorageOffline(recorded.volume.Name)
		}
		if recorded.files.exists(key) {
			return recorded, nil
		}
	}
	if main.health.Online && main.files.exists(key) {
		if placement != nil {
			pool.repair(ctx, key, main)
		}
		return main, nil
	}
	var offline *member
	for _, current := range members {
		if current == recorded || current == main {
			continue
		}
		if !current.health.Online {
			offline = current
			continue
		}
		if current.files.exists(key) {
			pool.repair(ctx, key, current)
			return current, nil
		}
	}
	if offline != nil {
		return nil, fault.StorageOffline(offline.volume.Name)
	}
	if !main.health.Online {
		return nil, fault.StorageOffline(main.volume.Name)
	}
	return main, nil
}

// repair records that key was found on current.
func (pool *Pool) repair(ctx context.Context, key string, current *member) {
	size := current.files.size(key)
	if err := pool.placements.PlaceObject(ctx, key, current.volume.ID, size); err != nil {
		pool.logger.WarnContext(ctx, "could not record where a stored file is", "volume", current.volume.ID, "error", err)
		return
	}
	pool.logger.InfoContext(ctx, "found a stored file on another volume than recorded", "volume", current.volume.ID)
}

// Locate returns the id of the volume holding key.
func (pool *Pool) Locate(ctx context.Context, key string) (string, error) {
	current, err := pool.locate(ctx, key)
	if err != nil {
		return "", err
	}
	return current.volume.ID, nil
}

// changed notes that a file was stored on, or removed from, a volume.
func (pool *Pool) changed(volumeID string) {
	pool.changesMu.Lock()
	defer pool.changesMu.Unlock()
	pool.changes[volumeID]++
}

// Changes counts the files stored on, or removed from, a volume since the server started, so a
// measurement of it can tell whether it is out of date.
func (pool *Pool) Changes(volumeID string) uint64 {
	pool.changesMu.Lock()
	defer pool.changesMu.Unlock()
	return pool.changes[volumeID]
}

// record notes that key was just committed on current.
func (pool *Pool) record(ctx context.Context, key string, current *member, size int64) error {
	pool.changed(current.volume.ID)
	if !pool.extras() {
		return nil
	}
	return pool.placements.PlaceObject(ctx, key, current.volume.ID, size)
}

// heldElsewhere returns the volume, other than target, already holding key, so a file stored
// again is not kept twice.
func (pool *Pool) heldElsewhere(ctx context.Context, key string, target *member) *member {
	if !pool.extras() {
		return nil
	}
	found, err := pool.locate(ctx, key)
	if err != nil || found == target || !found.files.exists(key) {
		return nil
	}
	return found
}

func (pool *Pool) Write(ctx context.Context, contentAddress string, content []byte) (string, error) {
	staged, err := pool.Stage(ctx, bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return "", err
	}
	defer staged.Discard()
	return staged.Commit(ctx, contentAddress)
}

// Stage writes content to a temporary file on the volume it will be kept on.
func (pool *Pool) Stage(ctx context.Context, content io.Reader, sizeHint int64) (uploads.StagedContent, error) {
	target, err := pool.choose(sizeHint)
	if err != nil {
		return nil, err
	}
	staged, err := target.files.Stage(ctx, content, sizeHint)
	if err != nil {
		pool.markFailed(ctx, target, err)
		return nil, err
	}
	return &poolStaged{pool: pool, target: target, inner: staged.(*stagedFile)}, nil
}

type poolStaged struct {
	pool   *Pool
	target *member
	inner  *stagedFile
}

func (staged *poolStaged) Size() int64 { return staged.inner.Size() }

func (staged *poolStaged) Discard() { staged.inner.Discard() }

// Commit moves the staged file to its content address on its volume and records it there. When
// another volume already holds that content, the staged copy is dropped.
func (staged *poolStaged) Commit(ctx context.Context, contentAddress string) (string, error) {
	if !isContentAddress(contentAddress) {
		return "", errors.New("storage: invalid content address")
	}
	key := keyFor(contentAddress)
	if existing := staged.pool.heldElsewhere(ctx, key, staged.target); existing != nil {
		staged.inner.Discard()
		return key, nil
	}
	size := staged.inner.Size()
	committed, err := staged.inner.Commit(ctx, contentAddress)
	if err != nil {
		return "", err
	}
	if err := staged.pool.record(ctx, committed, staged.target, size); err != nil {
		return "", err
	}
	return committed, nil
}

func (pool *Pool) Read(ctx context.Context, storagePath string) ([]byte, error) {
	current, err := pool.locate(ctx, storagePath)
	if err != nil {
		return nil, err
	}
	content, err := current.files.Read(ctx, storagePath)
	pool.markFailed(ctx, current, err)
	return content, err
}

func (pool *Pool) Open(ctx context.Context, storagePath string) (rom.StoredContent, error) {
	current, err := pool.locate(ctx, storagePath)
	if err != nil {
		return rom.StoredContent{}, err
	}
	content, err := current.files.Open(ctx, storagePath)
	pool.markFailed(ctx, current, err)
	return content, err
}

// LocalPath returns where a stored file lives on disk, for tools that need a path.
func (pool *Pool) LocalPath(storagePath string) (string, error) {
	current, err := pool.locate(context.Background(), storagePath)
	if err != nil {
		return "", err
	}
	return current.files.LocalPath(storagePath)
}

// Delete removes a stored file. A file on an offline volume is queued for deletion once the
// volume is back.
func (pool *Pool) Delete(ctx context.Context, storagePath string) error {
	if !isKey(storagePath) || !pool.extras() {
		pool.changed(storagedomain.MainVolumeID)
		return pool.Main().Delete(ctx, storagePath)
	}
	current, err := pool.locate(ctx, storagePath)
	if fault.IsCode(err, fault.CodeStorageOffline) {
		placement, findErr := pool.placements.FindObjectVolume(ctx, storagePath)
		if findErr != nil || placement == nil {
			return err
		}
		return pool.placements.MarkPendingDelete(ctx, storagePath, placement.VolumeID)
	}
	if err != nil {
		return err
	}
	if err := current.files.Delete(ctx, storagePath); err != nil {
		pool.markFailed(ctx, current, err)
		return err
	}
	pool.changed(current.volume.ID)
	if current.volume.Main() {
		return nil
	}
	return pool.placements.DeleteObject(ctx, storagePath)
}

// DeleteFrom removes the copy of key kept on volumeID, and its record when it is the recorded
// copy. It is for copies found by walking a volume.
func (pool *Pool) DeleteFrom(ctx context.Context, volumeID, key string) error {
	pool.mu.RLock()
	current, ok := pool.byID[volumeID]
	pool.mu.RUnlock()
	if !ok {
		return fmt.Errorf("storage: unknown volume %q", volumeID)
	}
	if !current.health.Online {
		return fault.StorageOffline(current.volume.Name)
	}
	if err := current.files.Delete(ctx, key); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	pool.changed(volumeID)
	if !pool.extras() {
		return nil
	}
	placement, err := pool.placements.FindObjectVolume(ctx, key)
	if err != nil || placement == nil || placement.VolumeID != volumeID {
		return err
	}
	return pool.placements.DeleteObject(ctx, key)
}

// DeleteDuplicate removes the copy of key on volumeID when key is kept, and readable, on another
// volume. It reports whether it removed it.
func (pool *Pool) DeleteDuplicate(ctx context.Context, volumeID, key string) (bool, error) {
	pool.moving.Lock()
	defer pool.moving.Unlock()
	kept, err := pool.locate(ctx, key)
	if err != nil || kept.volume.ID == volumeID || !kept.files.exists(key) {
		return false, err
	}
	pool.mu.RLock()
	current, ok := pool.byID[volumeID]
	pool.mu.RUnlock()
	if !ok || !current.health.Online {
		return false, nil
	}
	if err := current.files.Delete(ctx, key); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	pool.changed(volumeID)
	return true, nil
}

// WorkDir creates an empty folder for temporary work on the volume with the most room, so its
// results can be adopted there by renaming. The caller removes it.
func (pool *Pool) WorkDir() (string, error) {
	target, err := pool.choose(0)
	if err != nil {
		return "", err
	}
	return target.files.WorkDir()
}

// memberHolding returns the volume whose folder contains path.
func (pool *Pool) memberHolding(path string) *member {
	pool.mu.RLock()
	defer pool.mu.RUnlock()
	clean := filepath.Clean(path)
	var found *member
	for _, current := range pool.members {
		relative, err := filepath.Rel(current.root, clean)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
			continue
		}
		// A volume nested in another is refused when added; prefer the deepest match anyway.
		if found == nil || len(current.root) > len(found.root) {
			found = current
		}
	}
	return found
}

// Adopt moves a finished file from a work folder to its content address on the volume the work
// folder is on, and returns its key.
func (pool *Pool) Adopt(ctx context.Context, path, contentAddress string) (string, error) {
	target := pool.memberHolding(path)
	if target == nil {
		pool.mu.RLock()
		target = pool.byID[storagedomain.MainVolumeID]
		pool.mu.RUnlock()
	}
	if isContentAddress(contentAddress) {
		if existing := pool.heldElsewhere(ctx, keyFor(contentAddress), target); existing != nil {
			_ = os.Remove(path)
			return keyFor(contentAddress), nil
		}
	}
	var size int64
	if info, err := os.Stat(path); err == nil {
		size = info.Size()
	}
	key, err := target.files.Adopt(ctx, path, contentAddress)
	if err != nil {
		return "", err
	}
	if err := pool.record(ctx, key, target, size); err != nil {
		return "", err
	}
	return key, nil
}

// ReservePartial creates the file for an upload sent in parts on the volume it will be kept on.
func (pool *Pool) ReservePartial(ctx context.Context, sessionID string, size int64) error {
	target, err := pool.choose(size)
	if err != nil {
		return err
	}
	if err := target.files.ReservePartial(ctx, sessionID, size); err != nil {
		pool.markFailed(ctx, target, err)
		return err
	}
	return nil
}

// partialHolder returns the volume holding a partial upload. When no online volume holds it and
// one is offline, the upload is reported as offline.
func (pool *Pool) partialHolder(sessionID string) (*member, error) {
	pool.mu.RLock()
	members := append([]*member(nil), pool.members...)
	main := pool.byID[storagedomain.MainVolumeID]
	pool.mu.RUnlock()
	var offline *member
	for _, current := range members {
		if !current.health.Online {
			offline = current
			continue
		}
		path, err := current.files.partialPath(sessionID)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); err == nil {
			return current, nil
		}
	}
	if offline != nil {
		return nil, fault.StorageOffline(offline.volume.Name)
	}
	return main, nil
}

func (pool *Pool) AppendPartial(ctx context.Context, sessionID string, offset int64, content io.Reader) (int64, error) {
	holder, err := pool.partialHolder(sessionID)
	if err != nil {
		return 0, err
	}
	written, err := holder.files.AppendPartial(ctx, sessionID, offset, content)
	pool.markFailed(ctx, holder, err)
	return written, err
}

// CommitPartial moves a finished partial upload to its content address on its volume.
func (pool *Pool) CommitPartial(ctx context.Context, sessionID, contentAddress string) (string, error) {
	holder, err := pool.partialHolder(sessionID)
	if err != nil {
		return "", err
	}
	if isContentAddress(contentAddress) {
		if existing := pool.heldElsewhere(ctx, keyFor(contentAddress), holder); existing != nil {
			if err := holder.files.DiscardPartial(sessionID); err != nil {
				return "", err
			}
			return keyFor(contentAddress), nil
		}
	}
	var size int64
	if path, err := holder.files.partialPath(sessionID); err == nil {
		if info, err := os.Stat(path); err == nil {
			size = info.Size()
		}
	}
	key, err := holder.files.CommitPartial(ctx, sessionID, contentAddress)
	if err != nil {
		return "", err
	}
	if err := pool.record(ctx, key, holder, size); err != nil {
		return "", err
	}
	return key, nil
}

// DiscardPartial removes a partial upload from whichever volume holds it.
func (pool *Pool) DiscardPartial(sessionID string) error {
	holder, err := pool.partialHolder(sessionID)
	if err != nil {
		return err
	}
	return holder.files.DiscardPartial(sessionID)
}

// SweepStaged removes abandoned staged and partial uploads and work folders from every online
// volume.
func (pool *Pool) SweepStaged(olderThan, partialOlderThan time.Duration) (int, error) {
	removed := 0
	var errs []error
	for _, status := range pool.Volumes() {
		if !status.Health.Online {
			continue
		}
		count, err := New(status.Root).SweepStaged(olderThan, partialOlderThan)
		removed += count
		errs = append(errs, err)
	}
	return removed, errors.Join(errs...)
}

// WalkKeys calls visit with every file stored under a storage key on every online volume, each
// marked with its volume.
func (pool *Pool) WalkKeys(ctx context.Context, visit func(StoredKey) error) error {
	for _, status := range pool.Volumes() {
		if !status.Health.Online {
			continue
		}
		volumeID := status.Volume.ID
		err := New(status.Root).WalkKeys(ctx, func(stored StoredKey) error {
			stored.Volume = volumeID
			return visit(stored)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// WalkVolume calls visit with every file stored under a storage key on one volume.
func (pool *Pool) WalkVolume(ctx context.Context, volumeID string, visit func(StoredKey) error) error {
	status, ok := pool.Volume(volumeID)
	if !ok {
		return fmt.Errorf("storage: unknown volume %q", volumeID)
	}
	if !status.Health.Online {
		return fault.StorageOffline(status.Volume.Name)
	}
	return New(status.Root).WalkKeys(ctx, func(stored StoredKey) error {
		stored.Volume = volumeID
		return visit(stored)
	})
}

var (
	_ rom.Storage = (*Pool)(nil)
	_ interface {
		Stage(context.Context, io.Reader, int64) (uploads.StagedContent, error)
		HasRoomFor(int64) bool
		ReservePartial(context.Context, string, int64) error
		AppendPartial(context.Context, string, int64, io.Reader) (int64, error)
		CommitPartial(context.Context, string, string) (string, error)
		DiscardPartial(string) error
		LocalPath(string) (string, error)
		WorkDir() (string, error)
		Adopt(context.Context, string, string) (string, error)
	} = (*Pool)(nil)
)

// measureBatch is how many keys are classified at a time while measuring a volume.
const measureBatch = 500

// MeasureVolume walks a volume and adds up its stored files by kind, as classify says each one
// is kept for.
func (pool *Pool) MeasureVolume(ctx context.Context, volumeID string, classify func(context.Context, []string) (map[string]string, error)) (storagedomain.Measurement, error) {
	// Read first, so a change made during the walk leaves the measurement out of date.
	measurement := storagedomain.Measurement{MeasuredAt: pool.now(), Changes: pool.Changes(volumeID)}
	var batch []StoredKey
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		keys := make([]string, len(batch))
		for index, stored := range batch {
			keys[index] = stored.Key
		}
		kinds, err := classify(ctx, keys)
		if err != nil {
			return err
		}
		for _, stored := range batch {
			switch kinds[stored.Key] {
			case storagedomain.KindROM:
				measurement.ROM += stored.Size
			case storagedomain.KindImage:
				measurement.Image += stored.Size
			default:
				measurement.Other += stored.Size
			}
			measurement.Files++
		}
		batch = batch[:0]
		return nil
	}
	err := pool.WalkVolume(ctx, volumeID, func(stored StoredKey) error {
		batch = append(batch, stored)
		if len(batch) < measureBatch {
			return nil
		}
		return flush()
	})
	if err == nil {
		err = flush()
	}
	return measurement, err
}

// InspectFolder describes a folder offered as a new volume.
func (pool *Pool) InspectFolder(folder string) storagedomain.FolderInfo { return InspectFolder(folder) }

// MarkFolder marks folder as the volume with volumeID.
func (pool *Pool) MarkFolder(folder, volumeID string) error { return WriteMarker(folder, volumeID) }

// SameDevice reports whether two folders are on the same filesystem.
func (pool *Pool) SameDevice(first, second string) bool { return SameDevice(first, second) }

// errFound stops a walk at the first file.
var errFound = errors.New("found")

// HasStoredFiles reports whether a volume holds any stored file.
func (pool *Pool) HasStoredFiles(ctx context.Context, volumeID string) (bool, error) {
	err := pool.WalkVolume(ctx, volumeID, func(StoredKey) error { return errFound })
	if errors.Is(err, errFound) {
		return true, nil
	}
	return false, err
}

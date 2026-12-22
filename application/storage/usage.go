package storage

import (
	"context"
	"log/slog"
	"sync"
	"time"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

const (
	// HistoryDays is how many days of usage samples are kept and shown.
	HistoryDays = 90
	// usageStaleAfter is how old a volume's measurement may be before a snapshot measures it
	// again, in the background.
	usageStaleAfter = 15 * time.Minute
	// usageRecheckAfter is how old a measurement of a volume whose files changed since may be
	// before a snapshot measures it again.
	usageRecheckAfter = time.Minute
	// measureTimeout bounds one background measurement of every volume.
	measureTimeout = 30 * time.Minute
)

// UsagePool is the storage the usage is read from.
type UsagePool interface {
	Volumes() []storagedomain.VolumeStatus
	RoomForNewFiles() (int64, bool)
	MeasureVolume(ctx context.Context, volumeID string, classify func(context.Context, []string) (map[string]string, error)) (storagedomain.Measurement, error)
	// Changes counts the files stored on, or removed from, a volume.
	Changes(volumeID string) uint64
}

// UsageRepository classifies stored files and keeps the daily samples.
type UsageRepository interface {
	ClassifyStorageKeys(ctx context.Context, keys []string) (map[string]string, error)
	StorageByPlatform(ctx context.Context) ([]storagedomain.PlatformUsage, error)
	SaveSample(ctx context.Context, sample storagedomain.Sample) error
	Samples(ctx context.Context, sinceDay string) ([]storagedomain.Sample, error)
	PruneSamples(ctx context.Context, beforeDay string) (int64, error)
}

// DrainReader tells how far draining a volume has got.
type DrainReader interface {
	Progress(volumeID string) (storagedomain.DrainProgress, bool)
}

// Usage measures what the storage volumes hold. Free and total space are read at once; what
// the library's files take is found by walking each volume, which is kept and redone in the
// background when it is older than usageStaleAfter.
type Usage struct {
	pool       UsagePool
	repository UsageRepository
	drains     DrainReader
	logger     *slog.Logger
	now        func() time.Time
	// background runs a measurement without holding up the request asking for it.
	background func(func())

	mu           sync.Mutex
	measurements map[string]storagedomain.Measurement
	refreshing   bool
}

// NewUsage measures pool's volumes, classifying files with repository.
func NewUsage(pool UsagePool, repository UsageRepository, drains DrainReader, logger *slog.Logger) *Usage {
	if logger == nil {
		logger = slog.Default()
	}
	return &Usage{
		pool: pool, repository: repository, drains: drains, logger: logger, now: time.Now,
		background:   func(work func()) { go work() },
		measurements: map[string]storagedomain.Measurement{},
	}
}

// VolumeUsage is one volume as the storage page shows it.
type VolumeUsage struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Main     bool   `json:"main"`
	Position int    `json:"position"`
	State    string `json:"state" ts:"StorageVolumeState"`
	Online   bool   `json:"online"`
	// Reason says why an offline volume is offline.
	Reason   string `json:"reason,omitempty"`
	Measured bool   `json:"measured"`
	Total    int64  `json:"total_bytes"`
	Free     int64  `json:"free_bytes"`
	// Reserve is the free space the volume keeps, as set; the main volume also keeps
	// SystemReserve for the database and logs.
	Reserve       int64 `json:"reserve_bytes"`
	SystemReserve int64 `json:"system_reserve_bytes"`
	// Room is the free space new files may take, beyond the reserve.
	Room int64 `json:"room_bytes"`
	// ROM, Image and Other split the used space: the library's ROM files, its images, and
	// everything else on the disk (other programs' files, caches, files being uploaded).
	ROM        int64      `json:"rom_bytes"`
	Image      int64      `json:"image_bytes"`
	Other      int64      `json:"other_bytes"`
	Files      int64      `json:"files"`
	MeasuredAt *time.Time `json:"measured_at"`
	Drain      *DrainDTO  `json:"drain"`
}

// DrainDTO is how far draining a volume has got.
type DrainDTO struct {
	Moved      int    `json:"moved"`
	MovedBytes int64  `json:"moved_bytes"`
	Left       int    `json:"left"`
	LeftBytes  int64  `json:"left_bytes"`
	Failed     int    `json:"failed"`
	LastError  string `json:"last_error,omitempty"`
	Paused     string `json:"paused,omitempty"`
	Done       bool   `json:"done"`
}

// PlatformUsageDTO is how much one platform's ROM files take.
type PlatformUsageDTO struct {
	Platform string `json:"platform"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	Files    int64  `json:"files"`
}

// SnapshotDTO is the storage as it is now.
type SnapshotDTO struct {
	Volumes   []VolumeUsage      `json:"volumes"`
	Platforms []PlatformUsageDTO `json:"platforms"`
	// RoomForNewFiles adds up the room on every active, online volume; nil when no volume's
	// space can be measured.
	RoomForNewFiles *int64 `json:"room_for_new_files"`
}

// HistoryPoint is one volume's usage on one day.
type HistoryPoint struct {
	Day      string `json:"day"`
	VolumeID string `json:"volume_id"`
	Total    int64  `json:"total_bytes"`
	Free     int64  `json:"free_bytes"`
	ROM      int64  `json:"rom_bytes"`
	Image    int64  `json:"image_bytes"`
	Other    int64  `json:"other_bytes"`
}

// Snapshot returns every volume's usage and the ROM files' size by platform. A volume never
// measured is measured before answering; one measured too long ago is measured again in the
// background, and the answer carries the previous measurement meanwhile.
func (usage *Usage) Snapshot(ctx context.Context) (SnapshotDTO, error) {
	statuses := usage.pool.Volumes()
	var unmeasured []string
	stale := false
	usage.mu.Lock()
	for _, status := range statuses {
		if !status.Health.Online {
			continue
		}
		measurement, ok := usage.measurements[status.Volume.ID]
		switch {
		case !ok:
			unmeasured = append(unmeasured, status.Volume.ID)
		case usage.now().Sub(measurement.MeasuredAt) > usageStaleAfter:
			stale = true
		case usage.pool.Changes(status.Volume.ID) != measurement.Changes && usage.now().Sub(measurement.MeasuredAt) > usageRecheckAfter:
			// Files came or went since the walk: walk again, though not more than once a minute.
			stale = true
		}
	}
	usage.mu.Unlock()
	for _, id := range unmeasured {
		if err := usage.measure(ctx, id); err != nil {
			return SnapshotDTO{}, err
		}
	}
	if stale {
		usage.refreshInBackground()
	}

	snapshot := SnapshotDTO{Volumes: make([]VolumeUsage, 0, len(statuses))}
	for _, status := range statuses {
		snapshot.Volumes = append(snapshot.Volumes, usage.volumeUsage(status))
	}
	if room, ok := usage.pool.RoomForNewFiles(); ok {
		snapshot.RoomForNewFiles = &room
	}
	platforms, err := usage.repository.StorageByPlatform(ctx)
	if err != nil {
		return SnapshotDTO{}, err
	}
	snapshot.Platforms = make([]PlatformUsageDTO, len(platforms))
	for index, platform := range platforms {
		snapshot.Platforms[index] = PlatformUsageDTO{
			Platform: platform.Platform, Name: romdomain.PlatformName(platform.Platform), Bytes: platform.Bytes, Files: platform.Files,
		}
	}
	return snapshot, nil
}

func (usage *Usage) volumeUsage(status storagedomain.VolumeStatus) VolumeUsage {
	volume, health := status.Volume, status.Health
	view := VolumeUsage{
		ID: volume.ID, Name: volume.Name, Path: status.Root, Main: volume.Main(), Position: volume.Position,
		State: string(volume.State), Online: health.Online, Reason: health.Reason, Measured: health.Measured,
		Total: health.Total, Free: health.Free, Reserve: volume.Reserve, SystemReserve: volume.EffectiveReserve() - volume.Reserve,
		Room: status.Room(),
	}
	usage.mu.Lock()
	measurement, measured := usage.measurements[volume.ID]
	usage.mu.Unlock()
	if measured {
		at := measurement.MeasuredAt
		view.ROM, view.Image, view.Files, view.MeasuredAt = measurement.ROM, measurement.Image, measurement.Files, &at
	}
	if health.Measured {
		view.Other = max(health.Total-health.Free-view.ROM-view.Image, 0)
	}
	if usage.drains != nil {
		if progress, ok := usage.drains.Progress(volume.ID); ok {
			view.Drain = &DrainDTO{
				Moved: progress.Moved, MovedBytes: progress.MovedBytes, Left: progress.Left, LeftBytes: progress.LeftBytes,
				Failed: progress.Failed, LastError: progress.LastError, Paused: progress.Paused, Done: progress.Done,
			}
		}
	}
	return view
}

// measure walks one volume and keeps what it found.
func (usage *Usage) measure(ctx context.Context, volumeID string) error {
	measurement, err := usage.pool.MeasureVolume(ctx, volumeID, usage.repository.ClassifyStorageKeys)
	if err != nil {
		return err
	}
	usage.mu.Lock()
	usage.measurements[volumeID] = measurement
	usage.mu.Unlock()
	return nil
}

// MeasureAll walks every online volume now.
func (usage *Usage) MeasureAll(ctx context.Context) error {
	for _, status := range usage.pool.Volumes() {
		if !status.Health.Online {
			continue
		}
		if err := usage.measure(ctx, status.Volume.ID); err != nil {
			return err
		}
	}
	return nil
}

// Forget drops what is known of a volume, such as after it was removed or after a drain.
func (usage *Usage) Forget(volumeID string) {
	usage.mu.Lock()
	defer usage.mu.Unlock()
	delete(usage.measurements, volumeID)
}

func (usage *Usage) refreshInBackground() {
	usage.mu.Lock()
	if usage.refreshing {
		usage.mu.Unlock()
		return
	}
	usage.refreshing = true
	usage.mu.Unlock()
	usage.background(func() {
		defer func() {
			usage.mu.Lock()
			usage.refreshing = false
			usage.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), measureTimeout)
		defer cancel()
		if err := usage.MeasureAll(ctx); err != nil {
			usage.logger.Warn("could not measure storage usage", "error", err)
		}
	})
}

// Sample measures every online volume and records the day's sample of each, then forgets
// samples older than HistoryDays.
func (usage *Usage) Sample(ctx context.Context) error {
	if err := usage.MeasureAll(ctx); err != nil {
		return err
	}
	now := usage.now().UTC()
	day := now.Format(time.DateOnly)
	for _, status := range usage.pool.Volumes() {
		if !status.Health.Online || !status.Health.Measured {
			continue
		}
		view := usage.volumeUsage(status)
		if err := usage.repository.SaveSample(ctx, storagedomain.Sample{
			Day: day, VolumeID: view.ID, Total: view.Total, Free: view.Free, ROM: view.ROM, Image: view.Image, Other: view.Other,
		}); err != nil {
			return err
		}
	}
	_, err := usage.repository.PruneSamples(ctx, now.AddDate(0, 0, -HistoryDays).Format(time.DateOnly))
	return err
}

// History returns the samples of the last days days (at most HistoryDays), oldest first.
func (usage *Usage) History(ctx context.Context, days int) ([]HistoryPoint, error) {
	if days <= 0 || days > HistoryDays {
		days = HistoryDays
	}
	since := usage.now().UTC().AddDate(0, 0, -(days - 1)).Format(time.DateOnly)
	samples, err := usage.repository.Samples(ctx, since)
	if err != nil {
		return nil, err
	}
	points := make([]HistoryPoint, len(samples))
	for index, sample := range samples {
		points[index] = HistoryPoint{
			Day: sample.Day, VolumeID: sample.VolumeID, Total: sample.Total, Free: sample.Free,
			ROM: sample.ROM, Image: sample.Image, Other: sample.Other,
		}
	}
	return points, nil
}

// Measured returns the volumes with their last measurement, without measuring anything, for
// monitoring.
func (usage *Usage) Measured() []VolumeUsage {
	statuses := usage.pool.Volumes()
	views := make([]VolumeUsage, len(statuses))
	for index, status := range statuses {
		views[index] = usage.volumeUsage(status)
	}
	return views
}

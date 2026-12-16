package storage

import (
	"context"
	"testing"
	"time"

	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

type fakeUsagePool struct {
	statuses     []storagedomain.VolumeStatus
	measurements map[string]storagedomain.Measurement
	measured     []string
	room         int64
	changes      map[string]uint64
}

func (pool *fakeUsagePool) Volumes() []storagedomain.VolumeStatus { return pool.statuses }
func (pool *fakeUsagePool) RoomForNewFiles() (int64, bool)        { return pool.room, true }
func (pool *fakeUsagePool) MeasureVolume(ctx context.Context, volumeID string, classify func(context.Context, []string) (map[string]string, error)) (storagedomain.Measurement, error) {
	pool.measured = append(pool.measured, volumeID)
	measurement := pool.measurements[volumeID]
	measurement.Changes = pool.changes[volumeID]
	return measurement, nil
}
func (pool *fakeUsagePool) Changes(volumeID string) uint64 { return pool.changes[volumeID] }

type fakeUsageRepository struct {
	samples   []storagedomain.Sample
	prunedTo  string
	platforms []storagedomain.PlatformUsage
}

func (repository *fakeUsageRepository) ClassifyStorageKeys(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (repository *fakeUsageRepository) StorageByPlatform(context.Context) ([]storagedomain.PlatformUsage, error) {
	return repository.platforms, nil
}
func (repository *fakeUsageRepository) SaveSample(_ context.Context, sample storagedomain.Sample) error {
	repository.samples = append(repository.samples, sample)
	return nil
}
func (repository *fakeUsageRepository) Samples(_ context.Context, since string) ([]storagedomain.Sample, error) {
	var found []storagedomain.Sample
	for _, sample := range repository.samples {
		if sample.Day >= since {
			found = append(found, sample)
		}
	}
	return found, nil
}
func (repository *fakeUsageRepository) PruneSamples(_ context.Context, before string) (int64, error) {
	repository.prunedTo = before
	return 0, nil
}

type fakeDrains map[string]storagedomain.DrainProgress

func (drains fakeDrains) Progress(id string) (storagedomain.DrainProgress, bool) {
	progress, ok := drains[id]
	return progress, ok
}

func usageFixture() (*Usage, *fakeUsagePool, *fakeUsageRepository, *time.Time) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	pool := &fakeUsagePool{
		statuses: []storagedomain.VolumeStatus{
			{Volume: storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", State: storagedomain.StateActive},
				Health: storagedomain.Health{Online: true, Measured: true, Total: 1000 << 20, Free: 600 << 20}, Root: "/srv/storage"},
			{Volume: storagedomain.Volume{ID: "vol_nas", Name: "NAS", Path: "/mnt/nas", Position: 1, State: storagedomain.StateDraining, Reserve: 10},
				Health: storagedomain.Health{Online: true, Measured: true, Total: 100, Free: 90}, Root: "/mnt/nas"},
			{Volume: storagedomain.Volume{ID: "vol_usb", Name: "USB", Path: "/mnt/usb", Position: 2, State: storagedomain.StateActive},
				Health: storagedomain.Health{Reason: storagedomain.ReasonNoMarker}, Root: "/mnt/usb"},
		},
		measurements: map[string]storagedomain.Measurement{
			storagedomain.MainVolumeID: {ROM: 300 << 20, Image: 10 << 20, Files: 12, MeasuredAt: now},
			// More than the disk says it uses: "other" must not go negative.
			"vol_nas": {ROM: 50, Files: 1, MeasuredAt: now},
		},
		room: 42,
	}
	repository := &fakeUsageRepository{platforms: []storagedomain.PlatformUsage{{Platform: "psx", Bytes: 200, Files: 2}}}
	usage := NewUsage(pool, repository, fakeDrains{"vol_nas": {Moved: 3, Left: 1, LeftBytes: 50}}, nil)
	clock := now
	usage.now = func() time.Time { return clock }
	usage.background = func(work func()) { work() }
	return usage, pool, repository, &clock
}

func TestSnapshot(t *testing.T) {
	usage, pool, _, clock := usageFixture()
	ctx := context.Background()
	snapshot, err := usage.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(pool.measured) != 2 {
		t.Fatalf("measured %v; want the two online volumes, once each", pool.measured)
	}
	main, nas, usb := snapshot.Volumes[0], snapshot.Volumes[1], snapshot.Volumes[2]
	if !main.Main || main.Path != "/srv/storage" || main.ROM != 300<<20 || main.Image != 10<<20 || main.Other != 90<<20 ||
		main.Reserve != 0 || main.SystemReserve != storagedomain.MainSystemReserve || main.Room != (600<<20)-storagedomain.MainSystemReserve || main.MeasuredAt == nil {
		t.Fatalf("main = %+v", main)
	}
	if nas.Other != 0 || nas.Room != 80 || nas.Reserve != 10 || nas.SystemReserve != 0 || nas.State != "draining" || nas.Drain == nil || nas.Drain.Moved != 3 || nas.Drain.LeftBytes != 50 {
		t.Fatalf("nas = %+v (drain %+v)", nas, nas.Drain)
	}
	if usb.Online || usb.Reason != storagedomain.ReasonNoMarker || usb.Measured || usb.MeasuredAt != nil || usb.Room != 0 {
		t.Fatalf("usb = %+v", usb)
	}
	if snapshot.RoomForNewFiles == nil || *snapshot.RoomForNewFiles != 42 {
		t.Fatalf("room = %v", snapshot.RoomForNewFiles)
	}
	if len(snapshot.Platforms) != 1 || snapshot.Platforms[0].Name != "PlayStation" || snapshot.Platforms[0].Bytes != 200 {
		t.Fatalf("platforms = %+v", snapshot.Platforms)
	}

	// A fresh measurement is reused; a stale one is redone (in the background).
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 2 {
		t.Fatalf("measured again too soon: %v, %v", pool.measured, err)
	}
	*clock = clock.Add(usageStaleAfter + time.Minute)
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 4 {
		t.Fatalf("stale measurements were not redone: %v, %v", pool.measured, err)
	}
}

// A volume whose files changed since it was walked is walked again sooner, though not at once.
func TestSnapshotRemeasuresChangedVolumes(t *testing.T) {
	usage, pool, _, clock := usageFixture()
	ctx := context.Background()
	pool.changes = map[string]uint64{}
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 2 {
		t.Fatalf("first snapshot measured %v, %v", pool.measured, err)
	}
	pool.changes["vol_nas"] = 1
	*clock = clock.Add(usageRecheckAfter / 2)
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 2 {
		t.Fatalf("measured again within a minute of the last walk: %v, %v", pool.measured, err)
	}
	*clock = clock.Add(usageRecheckAfter)
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 4 {
		t.Fatalf("a changed volume was not measured again: %v, %v", pool.measured, err)
	}
	*clock = clock.Add(2 * usageRecheckAfter)
	if _, err := usage.Snapshot(ctx); err != nil || len(pool.measured) != 4 {
		t.Fatalf("measured again with nothing changed: %v, %v", pool.measured, err)
	}
}

func TestSampleAndHistory(t *testing.T) {
	usage, _, repository, clock := usageFixture()
	ctx := context.Background()
	repository.samples = []storagedomain.Sample{{Day: "2026-09-01", VolumeID: "main"}, {Day: "2026-12-01", VolumeID: "main", Free: 7}}
	if err := usage.Sample(ctx); err != nil {
		t.Fatal(err)
	}
	if repository.prunedTo != "2026-09-17" {
		t.Fatalf("pruned before %q, want 90 days back", repository.prunedTo)
	}
	saved := repository.samples[2:]
	if len(saved) != 2 || saved[0].Day != "2026-12-16" || saved[0].VolumeID != "main" || saved[0].ROM != 300<<20 || saved[0].Other != 90<<20 ||
		saved[1].VolumeID != "vol_nas" {
		t.Fatalf("saved = %+v; want one sample per online volume", saved)
	}
	history, err := usage.History(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || history[0].Day != "2026-12-01" || history[0].Free != 7 {
		t.Fatalf("history = %+v", history)
	}
	if all, _ := usage.History(ctx, 1000); len(all) != 3 {
		t.Fatalf("history capped at 90 days = %+v", all)
	}
	*clock = clock.AddDate(0, 0, 1)
	if today, _ := usage.History(ctx, 1); len(today) != 0 {
		t.Fatalf("history of one day = %+v", today)
	}
}

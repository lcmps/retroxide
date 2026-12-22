package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// memoryPlacements keeps volumes and placements in memory.
type memoryPlacements struct {
	mu      sync.Mutex
	volumes []storagedomain.Volume
	objects map[string]storagedomain.Placement
	calls   int
}

func newMemoryPlacements(volumes ...storagedomain.Volume) *memoryPlacements {
	return &memoryPlacements{volumes: volumes, objects: map[string]storagedomain.Placement{}}
}

func (placements *memoryPlacements) ListVolumes(context.Context) ([]storagedomain.Volume, error) {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placements.calls++
	return append([]storagedomain.Volume(nil), placements.volumes...), nil
}

func (placements *memoryPlacements) PlaceObject(_ context.Context, key, volumeID string, _ int64) error {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placements.calls++
	if volumeID == storagedomain.MainVolumeID {
		delete(placements.objects, key)
		return nil
	}
	placements.objects[key] = storagedomain.Placement{VolumeID: volumeID}
	return nil
}

func (placements *memoryPlacements) FindObjectVolume(_ context.Context, key string) (*storagedomain.Placement, error) {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placements.calls++
	placement, ok := placements.objects[key]
	if !ok {
		return nil, nil
	}
	return &placement, nil
}

func (placements *memoryPlacements) DeleteObject(_ context.Context, key string) error {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placements.calls++
	delete(placements.objects, key)
	return nil
}

func (placements *memoryPlacements) MarkPendingDelete(_ context.Context, key, volumeID string) error {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placements.calls++
	placements.objects[key] = storagedomain.Placement{VolumeID: volumeID, PendingDelete: true}
	return nil
}

func (placements *memoryPlacements) placement(key string) (storagedomain.Placement, bool) {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	placement, ok := placements.objects[key]
	return placement, ok
}

func (placements *memoryPlacements) setReserve(id string, reserve int64) {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	for index := range placements.volumes {
		if placements.volumes[index].ID == id {
			placements.volumes[index].Reserve = reserve
		}
	}
}

func (placements *memoryPlacements) setState(id string, state storagedomain.State) {
	placements.mu.Lock()
	defer placements.mu.Unlock()
	for index := range placements.volumes {
		if placements.volumes[index].ID == id {
			placements.volumes[index].State = state
		}
	}
}

// full is a reserve larger than any test machine's disk, so a volume keeping it has no room.
const full = int64(1) << 62

type poolFixture struct {
	pool       *Pool
	placements *memoryPlacements
	mainRoot   string
	diskRoot   string
}

// newPoolFixture makes a pool with the main volume and one extra volume, "disk". Both live on
// the test machine's temporary disk; reserves decide which has room.
func newPoolFixture(t *testing.T, mainReserve, diskReserve int64) poolFixture {
	t.Helper()
	base := t.TempDir()
	mainRoot, diskRoot := filepath.Join(base, "main"), filepath.Join(base, "disk")
	if err := os.MkdirAll(diskRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteMarker(diskRoot, "vol_disk"); err != nil {
		t.Fatal(err)
	}
	placements := newMemoryPlacements(
		storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", Position: 0, State: storagedomain.StateActive, Reserve: mainReserve},
		storagedomain.Volume{ID: "vol_disk", Name: "Disk", Path: diskRoot, Position: 1, State: storagedomain.StateActive, Reserve: diskReserve},
	)
	pool := NewPool(mainRoot, placements, nil)
	if err := pool.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	return poolFixture{pool: pool, placements: placements, mainRoot: mainRoot, diskRoot: diskRoot}
}

func addressOf(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

func storedAt(root, key string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(key)))
	return err == nil
}

// TestSingleVolumeUnchanged: with only the main volume, the pool stores files exactly where the
// storage folder always did, and never asks the database where they are.
func TestSingleVolumeUnchanged(t *testing.T) {
	root := t.TempDir()
	placements := newMemoryPlacements(storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", State: storagedomain.StateActive})
	pool := NewPool(root, placements, nil)
	if err := pool.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	callsAfterLoad := placements.calls
	ctx := context.Background()
	address := addressOf("rom bytes")
	key, err := pool.Write(ctx, address, []byte("rom bytes"))
	if err != nil || key != address[:2]+"/"+address || !storedAt(root, key) {
		t.Fatalf("Write() = %q, %v; want the usual key in the storage folder", key, err)
	}
	if content, err := pool.Read(ctx, key); err != nil || string(content) != "rom bytes" {
		t.Fatalf("Read() = %q, %v", content, err)
	}
	if path, err := pool.LocalPath(key); err != nil || path != filepath.Join(root, key[:2], address) {
		t.Fatalf("LocalPath() = %q, %v", path, err)
	}
	if err := pool.Delete(ctx, key); err != nil || storedAt(root, key) {
		t.Fatalf("Delete() = %v, still stored: %v", err, storedAt(root, key))
	}
	if placements.calls != callsAfterLoad {
		t.Fatalf("a single-volume pool asked the database %d times", placements.calls-callsAfterLoad)
	}
	// Without placements at all, it is the main volume alone.
	bare := NewPool(t.TempDir(), nil, nil)
	if _, err := bare.Write(ctx, address, []byte("rom bytes")); err != nil {
		t.Fatal(err)
	}
	if len(bare.Volumes()) != 1 || !bare.Volumes()[0].Health.Online {
		t.Fatalf("bare pool volumes = %+v", bare.Volumes())
	}
}

func TestPlacement(t *testing.T) {
	ctx := context.Background()
	t.Run("first volume with room", func(t *testing.T) {
		fixture := newPoolFixture(t, 0, 0)
		key, err := fixture.pool.Write(ctx, addressOf("a"), []byte("a"))
		if err != nil || !storedAt(fixture.mainRoot, key) || storedAt(fixture.diskRoot, key) {
			t.Fatalf("Write() = %q, %v; want it on the main volume, first in order", key, err)
		}
		if _, recorded := fixture.placements.placement(key); recorded {
			t.Fatal("a main-volume file must not be recorded")
		}
	})
	t.Run("spills to the next when the first keeps its reserve", func(t *testing.T) {
		fixture := newPoolFixture(t, full, 0)
		key, err := fixture.pool.Write(ctx, addressOf("b"), []byte("b"))
		if err != nil || !storedAt(fixture.diskRoot, key) || storedAt(fixture.mainRoot, key) {
			t.Fatalf("Write() = %q, %v; want it on the disk volume", key, err)
		}
		if placement, ok := fixture.placements.placement(key); !ok || placement.VolumeID != "vol_disk" {
			t.Fatalf("placement = %+v, %v", placement, ok)
		}
		if content, err := fixture.pool.Read(ctx, key); err != nil || string(content) != "b" {
			t.Fatalf("Read() = %q, %v", content, err)
		}
	})
	t.Run("draining volumes take nothing", func(t *testing.T) {
		fixture := newPoolFixture(t, full, 0)
		fixture.placements.setState("vol_disk", storagedomain.StateDraining)
		if err := fixture.pool.Load(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.pool.Write(ctx, addressOf("c"), []byte("c")); !fault.IsCode(err, fault.CodeInsufficientStorage) {
			t.Fatalf("Write() error = %v, want insufficient storage", err)
		}
		if fixture.pool.HasRoomFor(1) {
			t.Fatal("HasRoomFor() = true with no volume taking files")
		}
	})
	t.Run("too big for any volume", func(t *testing.T) {
		fixture := newPoolFixture(t, full, full)
		if _, err := fixture.pool.Stage(ctx, strings.NewReader("d"), 1); !fault.IsCode(err, fault.CodeInsufficientStorage) {
			t.Fatalf("Stage() error = %v, want insufficient storage", err)
		}
	})
	t.Run("unknown size goes where there is most room", func(t *testing.T) {
		// The main volume keeps 256 MiB more than its reserve, so the disk has more room.
		fixture := newPoolFixture(t, 0, 0)
		staged, err := fixture.pool.Stage(ctx, strings.NewReader("e"), 0)
		if err != nil {
			t.Fatal(err)
		}
		defer staged.Discard()
		key, err := staged.Commit(ctx, addressOf("e"))
		if err != nil || !storedAt(fixture.diskRoot, key) {
			t.Fatalf("Commit() = %q, %v; want it on the disk volume", key, err)
		}
	})
	t.Run("room for new files", func(t *testing.T) {
		fixture := newPoolFixture(t, full, 0)
		room, ok := fixture.pool.RoomForNewFiles()
		_, free, _ := diskSpace(fixture.diskRoot)
		// Free space moves as other processes write, so allow some slack; counting the main
		// volume too would double it.
		if diff := room - free; !ok || room <= 0 || diff > 64<<20 || diff < -(64<<20) {
			t.Fatalf("RoomForNewFiles() = %d, %v; want the disk's room only (free %d)", room, ok, free)
		}
	})
}

// TestStageOnPlacementVolume: a file is staged on the volume it will be kept on, so committing
// it is a rename and nothing is copied between disks.
func TestStageOnPlacementVolume(t *testing.T) {
	fixture := newPoolFixture(t, full, 0)
	ctx := context.Background()
	staged, err := fixture.pool.Stage(ctx, strings.NewReader("big rom"), 7)
	if err != nil {
		t.Fatal(err)
	}
	defer staged.Discard()
	inner := staged.(*poolStaged).inner
	if !strings.HasPrefix(inner.path, fixture.diskRoot+string(filepath.Separator)) {
		t.Fatalf("staged at %s, want inside the disk volume %s", inner.path, fixture.diskRoot)
	}
	entries, _ := os.ReadDir(fixture.mainRoot)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), stagedPrefix) {
			t.Fatalf("staged file %s on the main volume", entry.Name())
		}
	}
	key, err := staged.Commit(ctx, addressOf("big rom"))
	if err != nil || !storedAt(fixture.diskRoot, key) {
		t.Fatalf("Commit() = %q, %v", key, err)
	}
}

func TestOfflineVolume(t *testing.T) {
	fixture := newPoolFixture(t, full, 0)
	ctx := context.Background()
	var changes []string
	fixture.pool.OnHealthChange(func(_ context.Context, volume storagedomain.Volume, health storagedomain.Health) {
		changes = append(changes, volume.ID+":"+map[bool]string{true: "online", false: health.Reason}[health.Online])
	})
	key, err := fixture.pool.Write(ctx, addressOf("on the share"), []byte("on the share"))
	if err != nil || !storedAt(fixture.diskRoot, key) {
		t.Fatalf("Write() = %q, %v", key, err)
	}

	// The share comes unmounted: its marker goes with it.
	marker := filepath.Join(fixture.diskRoot, MarkerName)
	saved, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	fixture.pool.CheckHealth(ctx)
	if len(changes) != 1 || changes[0] != "vol_disk:no_marker" {
		t.Fatalf("changes = %v", changes)
	}
	if _, err := fixture.pool.Open(ctx, key); !fault.IsCode(err, fault.CodeStorageOffline) {
		t.Fatalf("Open() error = %v, want storage offline", err)
	}
	if _, err := fixture.pool.LocalPath(key); !fault.IsCode(err, fault.CodeStorageOffline) {
		t.Fatalf("LocalPath() error = %v, want storage offline", err)
	}
	// Nothing new lands on it, even with the main volume full.
	if _, err := fixture.pool.Write(ctx, addressOf("new"), []byte("new")); !fault.IsCode(err, fault.CodeInsufficientStorage) {
		t.Fatalf("Write() error = %v, want insufficient storage while the only other volume is offline", err)
	}
	fixture.placements.setReserve(storagedomain.MainVolumeID, 0)
	if err := fixture.pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := fixture.pool.Write(ctx, addressOf("new"), []byte("new"))
	if err != nil || !storedAt(fixture.mainRoot, other) || storedAt(fixture.diskRoot, other) {
		t.Fatalf("Write() = %q, %v; want it on the main volume", other, err)
	}
	// Deleting a file on the offline volume waits for it.
	if err := fixture.pool.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if placement, _ := fixture.placements.placement(key); !placement.PendingDelete {
		t.Fatalf("placement = %+v, want pending delete", placement)
	}
	if !storedAt(fixture.diskRoot, key) {
		t.Fatal("the file was removed from the disk underneath the share")
	}
	// A walk skips it.
	walked := map[string]string{}
	if err := fixture.pool.WalkKeys(ctx, func(stored StoredKey) error {
		walked[stored.Key] = stored.Volume
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := walked[key]; ok || walked[other] != storagedomain.MainVolumeID {
		t.Fatalf("walked = %v; want only the main volume's file", walked)
	}

	// Mounted again.
	if err := os.WriteFile(marker, saved, 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.pool.CheckHealth(ctx)
	if len(changes) != 2 || changes[1] != "vol_disk:online" {
		t.Fatalf("changes = %v", changes)
	}
	if err := fixture.pool.DeleteFrom(ctx, "vol_disk", key); err != nil || storedAt(fixture.diskRoot, key) {
		t.Fatalf("DeleteFrom() = %v", err)
	}
	if _, ok := fixture.placements.placement(key); ok {
		t.Fatal("the placement should be forgotten once deleted")
	}
}

func TestPoolRepairsPlacement(t *testing.T) {
	fixture := newPoolFixture(t, 0, 0)
	ctx := context.Background()
	// A file renamed onto the disk volume by a process that crashed before recording it.
	address := addressOf("orphan")
	if _, err := New(fixture.diskRoot).Write(ctx, address, []byte("orphan")); err != nil {
		t.Fatal(err)
	}
	key := keyFor(address)
	content, err := fixture.pool.Read(ctx, key)
	if err != nil || string(content) != "orphan" {
		t.Fatalf("Read() = %q, %v", content, err)
	}
	if placement, ok := fixture.placements.placement(key); !ok || placement.VolumeID != "vol_disk" {
		t.Fatalf("placement = %+v, %v; want it repaired", placement, ok)
	}
	// A record pointing at the wrong volume is repaired too.
	if err := fixture.placements.PlaceObject(ctx, key, "vol_gone", 0); err != nil {
		t.Fatal(err)
	}
	if volume, err := fixture.pool.Locate(ctx, key); err != nil || volume != "vol_disk" {
		t.Fatalf("Locate() = %q, %v", volume, err)
	}
	// Missing everywhere: the usual not-found error, never "offline".
	if _, err := fixture.pool.Open(ctx, keyFor(addressOf("nowhere"))); err == nil || fault.IsCode(err, fault.CodeStorageOffline) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Open(missing) error = %v, want not exist", err)
	}
}

func TestPoolKeepsOneCopy(t *testing.T) {
	fixture := newPoolFixture(t, full, 0)
	ctx := context.Background()
	key, err := fixture.pool.Write(ctx, addressOf("same"), []byte("same"))
	if err != nil || !storedAt(fixture.diskRoot, key) {
		t.Fatal(err)
	}
	// The disk fills; the same content uploaded again goes nowhere new.
	fixture.placements.setReserve("vol_disk", full)
	fixture.placements.setReserve(storagedomain.MainVolumeID, 0)
	if err := fixture.pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := fixture.pool.Write(ctx, addressOf("same"), []byte("same"))
	if err != nil || again != key || storedAt(fixture.mainRoot, key) {
		t.Fatalf("Write(again) = %q, %v; main has a copy: %v", again, err, storedAt(fixture.mainRoot, key))
	}
	// A copy that exists twice (as after a crash mid-move) can be dropped from the volume that
	// does not hold the recorded one.
	if _, err := New(fixture.mainRoot).Write(ctx, addressOf("same"), []byte("same")); err != nil {
		t.Fatal(err)
	}
	removed, err := fixture.pool.DeleteDuplicate(ctx, storagedomain.MainVolumeID, key)
	if err != nil || !removed || storedAt(fixture.mainRoot, key) || !storedAt(fixture.diskRoot, key) {
		t.Fatalf("DeleteDuplicate() = %v, %v", removed, err)
	}
	if removed, err := fixture.pool.DeleteDuplicate(ctx, "vol_disk", key); err != nil || removed {
		t.Fatalf("the only copy must never be removed as a duplicate: %v, %v", removed, err)
	}
}

func TestPoolPartialUploads(t *testing.T) {
	fixture := newPoolFixture(t, full, 0)
	ctx := context.Background()
	if err := fixture.pool.ReservePartial(ctx, "session-1", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fixture.diskRoot, partialPrefix+"session-1"+partialSuffix)); err != nil {
		t.Fatalf("the partial upload should be on the disk volume: %v", err)
	}
	if _, err := fixture.pool.AppendPartial(ctx, "session-1", 0, strings.NewReader("hello ")); err != nil {
		t.Fatal(err)
	}
	// After a restart, the next part finds the upload's volume.
	restarted := NewPool(fixture.mainRoot, fixture.placements, nil)
	if err := restarted.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.AppendPartial(ctx, "session-1", 6, strings.NewReader("rom!")); err != nil {
		t.Fatal(err)
	}
	key, err := restarted.CommitPartial(ctx, "session-1", addressOf("hello rom!"))
	if err != nil || !storedAt(fixture.diskRoot, key) {
		t.Fatalf("CommitPartial() = %q, %v", key, err)
	}
	if placement, ok := fixture.placements.placement(key); !ok || placement.VolumeID != "vol_disk" {
		t.Fatalf("placement = %+v, %v", placement, ok)
	}
	if err := restarted.ReservePartial(ctx, "session-2", 4); err != nil {
		t.Fatal(err)
	}
	if err := restarted.DiscardPartial("session-2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fixture.diskRoot, partialPrefix+"session-2"+partialSuffix)); !os.IsNotExist(err) {
		t.Fatalf("discarded partial upload still there: %v", err)
	}
}

func TestPoolWorkAndAdopt(t *testing.T) {
	fixture := newPoolFixture(t, 0, 0)
	ctx := context.Background()
	work, err := fixture.pool.WorkDir()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(work)
	if !strings.HasPrefix(work, fixture.diskRoot) {
		t.Fatalf("work folder %s, want it on the volume with most room (%s)", work, fixture.diskRoot)
	}
	result := filepath.Join(work, "disc.chd")
	if err := os.WriteFile(result, []byte("compressed"), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := fixture.pool.Adopt(ctx, result, addressOf("compressed"))
	if err != nil || !storedAt(fixture.diskRoot, key) {
		t.Fatalf("Adopt() = %q, %v", key, err)
	}
	if placement, ok := fixture.placements.placement(key); !ok || placement.VolumeID != "vol_disk" {
		t.Fatalf("placement = %+v, %v", placement, ok)
	}
	opened, err := fixture.pool.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	content, _ := io.ReadAll(opened)
	if !bytes.Equal(content, []byte("compressed")) {
		t.Fatalf("Open() content = %q", content)
	}
}

func TestPoolSweepsStagedOnEveryVolume(t *testing.T) {
	fixture := newPoolFixture(t, 0, 0)
	for _, root := range []string{fixture.mainRoot, fixture.diskRoot} {
		path := filepath.Join(root, stagedPrefix+"old"+stagedSuffix)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := fixture.pool.SweepStaged(time.Minute, time.Hour); err != nil || removed != 2 {
		t.Fatalf("SweepStaged() = %d, %v; want 2", removed, err)
	}
}

// Storing and removing a file counts as a change of the volume it is on, and a measurement
// remembers the count it was taken at.
func TestPoolCountsChanges(t *testing.T) {
	ctx := context.Background()
	pool := NewPool(t.TempDir(), nil, nil)
	content := []byte("counted")
	sum := sha256.Sum256(content)
	key, err := pool.Write(ctx, hex.EncodeToString(sum[:]), content)
	if err != nil {
		t.Fatal(err)
	}
	if changes := pool.Changes(storagedomain.MainVolumeID); changes != 1 {
		t.Fatalf("changes after a write = %d, want 1", changes)
	}
	measurement, err := pool.MeasureVolume(ctx, storagedomain.MainVolumeID, func(context.Context, []string) (map[string]string, error) { return nil, nil })
	if err != nil || measurement.Changes != 1 || measurement.Files != 1 {
		t.Fatalf("measurement = %+v, %v", measurement, err)
	}
	if err := pool.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if changes := pool.Changes(storagedomain.MainVolumeID); changes != 2 {
		t.Fatalf("changes after a delete = %d, want 2", changes)
	}
}

// A share whose server is down can block whoever reads its folder. Its check must not hold up the
// other volumes' checks, and must not be started again while the first one is still stuck.
func TestStuckVolumeCountsAsUnresponsive(t *testing.T) {
	fixture := newPoolFixture(t, 0, 0)
	previous := healthCheckTimeout
	healthCheckTimeout = 50 * time.Millisecond
	t.Cleanup(func() { healthCheckTimeout = previous })

	release := make(chan struct{})
	var mu sync.Mutex
	stuckChecks := 0
	fixture.pool.checkVolume = func(folder, volumeID string, now time.Time) storagedomain.Health {
		if volumeID == "vol_disk" {
			mu.Lock()
			stuckChecks++
			mu.Unlock()
			<-release
		}
		return CheckVolume(folder, volumeID, now)
	}

	health := func(id string) storagedomain.Health {
		status, ok := fixture.pool.Volume(id)
		if !ok {
			t.Fatalf("volume %s is missing", id)
		}
		return status.Health
	}
	for round := range 2 {
		started := time.Now()
		fixture.pool.CheckHealth(context.Background())
		if elapsed := time.Since(started); elapsed > time.Second {
			t.Fatalf("round %d took %s; a stuck volume held it up", round, elapsed)
		}
		if got := health("vol_disk"); got.Online || got.Reason != storagedomain.ReasonUnresponsive {
			t.Fatalf("round %d: stuck volume health = %+v, want unresponsive", round, got)
		}
		if got := health(storagedomain.MainVolumeID); !got.Online {
			t.Fatalf("round %d: main volume health = %+v, want online", round, got)
		}
	}
	mu.Lock()
	if stuckChecks != 1 {
		t.Fatalf("the stuck volume was checked %d times, want once until its check returns", stuckChecks)
	}
	mu.Unlock()

	// Once the stuck check returns, the next round checks the volume again and finds it well.
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for !health("vol_disk").Online {
		if time.Now().After(deadline) {
			t.Fatalf("volume did not come back: %+v", health("vol_disk"))
		}
		time.Sleep(10 * time.Millisecond)
		fixture.pool.CheckHealth(context.Background())
	}
}

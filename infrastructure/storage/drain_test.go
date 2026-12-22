package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// drainFixture holds a file on the disk volume, then sets the disk to drain and gives the main
// volume room, so moves go disk → main.
func drainFixture(t *testing.T, contents ...string) (poolFixture, []string) {
	t.Helper()
	fixture := newPoolFixture(t, full, 0)
	ctx := context.Background()
	var keys []string
	for _, content := range contents {
		key, err := fixture.pool.Write(ctx, addressOf(content), []byte(content))
		if err != nil || !storedAt(fixture.diskRoot, key) {
			t.Fatalf("Write(%q) = %q, %v", content, key, err)
		}
		keys = append(keys, key)
	}
	fixture.placements.setState("vol_disk", storagedomain.StateDraining)
	fixture.placements.setReserve(storagedomain.MainVolumeID, 0)
	if err := fixture.pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return fixture, keys
}

// TestMoveSurvivesCrashAtEachStep stops a move after each of its steps, as a crash would, and
// checks the file stays readable, then that running the move again finishes it.
func TestMoveSurvivesCrashAtEachStep(t *testing.T) {
	crash := errors.New("crash")
	for _, step := range []string{moveStepCopied, moveStepRenamed, moveStepRecorded} {
		t.Run(step, func(t *testing.T) {
			fixture, keys := drainFixture(t, "moving rom")
			key, ctx := keys[0], context.Background()
			fixture.pool.afterMoveStep = func(done string) error {
				if done == step {
					return crash
				}
				return nil
			}
			if _, err := fixture.pool.MoveKey(ctx, key, "vol_disk"); !errors.Is(err, crash) {
				t.Fatalf("MoveKey() error = %v, want the crash", err)
			}
			if content, err := fixture.pool.Read(ctx, key); err != nil || string(content) != "moving rom" {
				t.Fatalf("after a crash at %s, Read() = %q, %v", step, content, err)
			}
			if !storedAt(fixture.diskRoot, key) {
				t.Fatal("the source was removed before the move finished")
			}

			fixture.pool.afterMoveStep = nil
			size, err := fixture.pool.MoveKey(ctx, key, "vol_disk")
			if err != nil || size != int64(len("moving rom")) {
				t.Fatalf("MoveKey() again = %d, %v", size, err)
			}
			if storedAt(fixture.diskRoot, key) || !storedAt(fixture.mainRoot, key) {
				t.Fatalf("after the move: on disk %v, on main %v", storedAt(fixture.diskRoot, key), storedAt(fixture.mainRoot, key))
			}
			if _, recorded := fixture.placements.placement(key); recorded {
				t.Fatal("a file moved to the main volume must lose its record")
			}
			if content, err := fixture.pool.Read(ctx, key); err != nil || string(content) != "moving rom" {
				t.Fatalf("Read() = %q, %v", content, err)
			}
			entries, _ := os.ReadDir(fixture.mainRoot)
			for _, entry := range entries {
				if !entry.IsDir() && entry.Name() != MarkerName {
					t.Fatalf("left behind on the main volume: %s", entry.Name())
				}
			}
		})
	}
}

// A file larger than one copy block is moved whole, whether it is copied or its blocks shared.
func TestMoveCopiesEveryBlock(t *testing.T) {
	content := strings.Repeat("0123456789abcdef", (3*writeBufferSize+12345)/16)
	fixture, keys := drainFixture(t, content)
	ctx := context.Background()
	if size, err := fixture.pool.MoveKey(ctx, keys[0], "vol_disk"); err != nil || size != int64(len(content)) {
		t.Fatalf("MoveKey() = %d, %v", size, err)
	}
	if got, err := fixture.pool.Read(ctx, keys[0]); err != nil || string(got) != content || !storedAt(fixture.mainRoot, keys[0]) {
		t.Fatalf("after the move: %d bytes, %v", len(got), err)
	}
}

func TestMoveKeepsSourceWhenCopyIsCorrupt(t *testing.T) {
	fixture, keys := drainFixture(t, "good")
	key, ctx := keys[0], context.Background()
	// The stored file rotted: its content no longer matches its address.
	if err := os.WriteFile(filepath.Join(fixture.diskRoot, filepath.FromSlash(key)), []byte("rotten"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.pool.MoveKey(ctx, key, "vol_disk"); !errors.Is(err, ErrCorruptCopy) {
		t.Fatalf("MoveKey() error = %v, want a corrupt copy", err)
	}
	if !storedAt(fixture.diskRoot, key) || storedAt(fixture.mainRoot, key) {
		t.Fatal("a corrupt copy must be dropped and its source kept")
	}
	if placement, ok := fixture.placements.placement(key); !ok || placement.VolumeID != "vol_disk" {
		t.Fatalf("placement = %+v, %v; want it unchanged", placement, ok)
	}
}

func TestDrainer(t *testing.T) {
	fixture, keys := drainFixture(t, "one", "two")
	ctx := context.Background()
	var finished []int
	drainer := NewDrainer(fixture.pool, func(_ context.Context, volume storagedomain.Volume, moved int, bytes int64) {
		if volume.ID != "vol_disk" || bytes != 6 {
			t.Errorf("finished %s with %d bytes", volume.ID, bytes)
		}
		finished = append(finished, moved)
	})
	drainer.Round(ctx)
	progress, ok := drainer.Progress("vol_disk")
	if !ok || !progress.Done || progress.Moved != 2 || progress.MovedBytes != 6 || progress.Left != 0 || progress.Failed != 0 {
		t.Fatalf("progress = %+v, %v", progress, ok)
	}
	for _, key := range keys {
		if storedAt(fixture.diskRoot, key) || !storedAt(fixture.mainRoot, key) {
			t.Fatalf("%s was not moved", key)
		}
	}
	drainer.Round(ctx)
	if len(finished) != 1 || finished[0] != 2 {
		t.Fatalf("finished = %v; want one event for the drain", finished)
	}
	// No longer draining: its progress is forgotten.
	fixture.placements.setState("vol_disk", storagedomain.StateActive)
	if err := fixture.pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	drainer.Round(ctx)
	if _, ok := drainer.Progress("vol_disk"); ok {
		t.Fatal("progress kept for a volume no longer draining")
	}
}

func TestDrainerPausesWithoutRoom(t *testing.T) {
	fixture, keys := drainFixture(t, "stuck")
	ctx := context.Background()
	fixture.placements.setReserve(storagedomain.MainVolumeID, full)
	if err := fixture.pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	drainer := NewDrainer(fixture.pool, nil)
	drainer.Round(ctx)
	progress, _ := drainer.Progress("vol_disk")
	if progress.Paused != "no_room" || progress.Done || progress.Left != 1 || progress.LeftBytes != 5 {
		t.Fatalf("progress = %+v; want paused for room", progress)
	}
	if !storedAt(fixture.diskRoot, keys[0]) {
		t.Fatal("the file must stay where it is")
	}
}

package storage

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

func TestCheckVolumeReasons(t *testing.T) {
	now := time.Now()
	t.Run("missing", func(t *testing.T) {
		health := CheckVolume(filepath.Join(t.TempDir(), "gone"), "vol_a", now)
		if health.Online || health.Reason != storagedomain.ReasonMissing {
			t.Fatalf("health = %+v, want offline missing", health)
		}
	})
	t.Run("a file, not a folder", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if health := CheckVolume(path, "vol_a", now); health.Online || health.Reason != storagedomain.ReasonMissing {
			t.Fatalf("health = %+v, want offline missing", health)
		}
	})
	t.Run("no marker", func(t *testing.T) {
		health := CheckVolume(t.TempDir(), "vol_a", now)
		if health.Online || health.Reason != storagedomain.ReasonNoMarker {
			t.Fatalf("health = %+v, want offline no_marker", health)
		}
		if !health.Measured || health.Total <= 0 {
			t.Fatalf("health = %+v, want space measured even when offline", health)
		}
	})
	t.Run("another volume's marker", func(t *testing.T) {
		folder := t.TempDir()
		if err := WriteMarker(folder, "vol_b"); err != nil {
			t.Fatal(err)
		}
		if health := CheckVolume(folder, "vol_a", now); health.Online || health.Reason != storagedomain.ReasonWrongMarker {
			t.Fatalf("health = %+v, want offline wrong_marker", health)
		}
	})
	t.Run("an unreadable marker", func(t *testing.T) {
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, MarkerName), []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		if health := CheckVolume(folder, "vol_a", now); health.Online || health.Reason != storagedomain.ReasonError {
			t.Fatalf("health = %+v, want offline error", health)
		}
	})
	t.Run("read only", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs folder permissions that bind the test's user")
		}
		folder := t.TempDir()
		if err := WriteMarker(folder, "vol_a"); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(folder, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o755) })
		if health := CheckVolume(folder, "vol_a", now); health.Online || health.Reason != storagedomain.ReasonReadOnly {
			t.Fatalf("health = %+v, want offline read_only", health)
		}
	})
	t.Run("online", func(t *testing.T) {
		folder := t.TempDir()
		if err := WriteMarker(folder, "vol_a"); err != nil {
			t.Fatal(err)
		}
		health := CheckVolume(folder, "vol_a", now)
		if !health.Online || health.Reason != "" || !health.CheckedAt.Equal(now) {
			t.Fatalf("health = %+v, want online", health)
		}
		if _, err := os.Stat(filepath.Join(folder, probeName)); !os.IsNotExist(err) {
			t.Fatalf("probe file left behind: %v", err)
		}
	})
}

func TestMainVolumeIsCreatedAndMarked(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "storage")
	health := CheckVolume(folder, storagedomain.MainVolumeID, time.Now())
	if !health.Online {
		t.Fatalf("health = %+v, want the main volume online", health)
	}
	if id, err := ReadMarker(folder); err != nil || id != storagedomain.MainVolumeID {
		t.Fatalf("ReadMarker() = %q, %v; want main", id, err)
	}
}

// TestUnmountedShareGetsNoWrites: a share that came unmounted leaves its empty mount point; the
// volume must go offline rather than take files onto the disk underneath.
func TestUnmountedShareGetsNoWrites(t *testing.T) {
	mountPoint := t.TempDir()
	if err := WriteMarker(mountPoint, "vol_share"); err != nil {
		t.Fatal(err)
	}
	if health := CheckVolume(mountPoint, "vol_share", time.Now()); !health.Online {
		t.Fatalf("health = %+v, want online while mounted", health)
	}
	// Unmounting takes the share's files, marker included, away.
	if err := os.Remove(filepath.Join(mountPoint, MarkerName)); err != nil {
		t.Fatal(err)
	}
	health := CheckVolume(mountPoint, "vol_share", time.Now())
	if health.Online || health.Reason != storagedomain.ReasonNoMarker {
		t.Fatalf("health = %+v, want offline no_marker", health)
	}
	if _, err := ReadMarker(mountPoint); err != ErrNoMarker {
		t.Fatalf("an extra volume's marker must never be recreated; ReadMarker() error = %v", err)
	}
}

func TestSameDevice(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	if runtime.GOOS == "windows" {
		if SameDevice(first, second) {
			t.Fatal("SameDevice() = true on Windows, where it cannot be told")
		}
		return
	}
	if !SameDevice(first, second) {
		t.Fatal("two temporary folders should share a filesystem")
	}
	if SameDevice(first, filepath.Join(first, "missing")) {
		t.Fatal("SameDevice() = true for a missing folder")
	}
}

func TestRoom(t *testing.T) {
	health := storagedomain.Health{Measured: true, Free: 100}
	if got := health.Room(30); got != 70 {
		t.Fatalf("Room(30) = %d, want 70", got)
	}
	if got := health.Room(300); got != 0 {
		t.Fatalf("Room(300) = %d, want 0", got)
	}
	if got := (storagedomain.Health{Free: 100}).Room(0); got != 0 {
		t.Fatalf("unmeasured Room() = %d, want 0", got)
	}
}

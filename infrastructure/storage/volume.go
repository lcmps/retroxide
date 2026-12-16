package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// MarkerName is the file that marks a folder as a volume of this installation. A network share
// that came unmounted leaves its mount point behind as an empty folder; without the marker,
// files would be written onto the local disk underneath it.
const MarkerName = ".retroxide-volume"

// probeName is written and removed to check that a volume takes writes.
const probeName = ".retroxide-probe"

// ErrNoMarker reports a folder that holds no volume marker.
var ErrNoMarker = errors.New("storage: the folder is not marked as a volume")

type marker struct {
	Volume string `json:"volume"`
}

// WriteMarker marks folder as the volume with id, flushing the marker to disk.
func WriteMarker(folder, volumeID string) error {
	content, err := json.Marshal(marker{Volume: volumeID})
	if err != nil {
		return err
	}
	path := filepath.Join(folder, MarkerName)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, content, 0o644); err != nil {
		return fmt.Errorf("writing volume marker: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)
		return fmt.Errorf("writing volume marker: %w", err)
	}
	return syncFolder(folder)
}

// ReadMarker returns the id of the volume folder is marked as, or ErrNoMarker.
func ReadMarker(folder string) (string, error) {
	content, err := os.ReadFile(filepath.Join(folder, MarkerName))
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNoMarker
	}
	if err != nil {
		return "", err
	}
	var parsed marker
	if err := json.Unmarshal(content, &parsed); err != nil || parsed.Volume == "" {
		return "", fmt.Errorf("storage: the volume marker in %s cannot be read", folder)
	}
	return parsed.Volume, nil
}

// CheckVolume finds whether the folder of the volume with id is usable: it exists, carries the
// volume's marker, and takes writes. The main volume is the storage folder Retroxide has always
// used, so it is created, and marked, when it is not yet.
func CheckVolume(folder, volumeID string, now time.Time) storagedomain.Health {
	health := storagedomain.Health{CheckedAt: now}
	main := volumeID == storagedomain.MainVolumeID
	if main {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			health.Reason = storagedomain.ReasonError
			return health
		}
	}
	info, err := os.Stat(folder)
	switch {
	case errors.Is(err, os.ErrNotExist):
		health.Reason = storagedomain.ReasonMissing
		return health
	case err != nil:
		health.Reason = storagedomain.ReasonError
		return health
	case !info.IsDir():
		health.Reason = storagedomain.ReasonMissing
		return health
	}
	health.Total, health.Free, health.Measured = diskSpace(folder)
	found, err := ReadMarker(folder)
	switch {
	case errors.Is(err, ErrNoMarker) && main:
		if err := WriteMarker(folder, volumeID); err != nil {
			health.Reason = storagedomain.ReasonReadOnly
			return health
		}
	case errors.Is(err, ErrNoMarker):
		health.Reason = storagedomain.ReasonNoMarker
		return health
	case err != nil:
		health.Reason = storagedomain.ReasonError
		return health
	case found != volumeID:
		health.Reason = storagedomain.ReasonWrongMarker
		return health
	}
	probe := filepath.Join(folder, probeName)
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		health.Reason = storagedomain.ReasonReadOnly
		return health
	}
	_ = os.Remove(probe)
	health.Online = true
	return health
}

// DiskSpace returns the size of the disk holding path and the bytes available on it to this
// process, or false when they cannot be measured.
func DiskSpace(path string) (total, free int64, ok bool) {
	return diskSpace(path)
}

// SameDevice reports whether two folders are on the same filesystem, and false when that cannot
// be told.
func SameDevice(first, second string) bool {
	a, okA := deviceID(first)
	b, okB := deviceID(second)
	return okA && okB && a == b
}

// freshDiskEntries are what a newly formatted disk or share may already hold; a folder holding
// only these counts as empty.
var freshDiskEntries = map[string]bool{
	"lost+found": true, "System Volume Information": true, "$RECYCLE.BIN": true,
	".Trashes": true, ".Trash-1000": true, ".DS_Store": true, ".Spotlight-V100": true, ".fseventsd": true,
	"@eaDir": true, "#recycle": true, ".snapshot": true, ".snapshots": true,
}

// InspectFolder describes a folder offered as a new volume.
func InspectFolder(folder string) storagedomain.FolderInfo {
	var info storagedomain.FolderInfo
	stat, err := os.Stat(folder)
	if err != nil {
		return info
	}
	info.Exists, info.Folder = true, stat.IsDir()
	if !info.Folder {
		return info
	}
	switch marker, err := ReadMarker(folder); {
	case err == nil:
		info.Marker = marker
	case !errors.Is(err, ErrNoMarker):
		info.UnreadableMarker = true
	}
	entries, err := os.ReadDir(folder)
	if err == nil {
		info.Empty = true
		for _, entry := range entries {
			if !freshDiskEntries[entry.Name()] && entry.Name() != MarkerName {
				info.Empty = false
				break
			}
		}
	}
	probe := filepath.Join(folder, probeName)
	if os.WriteFile(probe, nil, 0o600) == nil {
		_ = os.Remove(probe)
		info.Writable = true
	}
	return info
}

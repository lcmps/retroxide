// Package storage describes the volumes the library is kept on: the main storage folder, and
// any further disks or mounted network shares an administrator adds.
package storage

import "time"

// MainVolumeID names the main volume, whose folder is RETROXIDE_STORAGE_ROOT.
const MainVolumeID = "main"

// MaxVolumes is the most volumes an installation may have, the main one included.
const MaxVolumes = 16

// MaxReserve is the largest reserve a volume may keep free.
const MaxReserve int64 = 1 << 40

// DefaultReserve is the free space a new volume keeps unless told otherwise.
const DefaultReserve int64 = 10 << 30

// State says whether a volume takes new files.
type State string

const (
	// StateActive volumes take new files in their order.
	StateActive State = "active"
	// StateDraining volumes take no new files, and their files are moved to the others.
	StateDraining State = "draining"
	// StateRetired volumes were removed; their row is kept so their folder can be recognised
	// and added back.
	StateRetired State = "retired"
)

// Volume is one place stored files are kept.
type Volume struct {
	ID   string
	Name string
	// Path is the volume's folder. The main volume's comes from the configuration.
	Path     string
	Position int
	State    State
	// Reserve is the free space new files must leave on the volume.
	Reserve   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Main reports whether the volume is the main one.
func (volume Volume) Main() bool { return volume.ID == MainVolumeID }

// Reasons a volume is offline.
const (
	ReasonMissing     = "missing"
	ReasonNoMarker    = "no_marker"
	ReasonWrongMarker = "wrong_marker"
	ReasonReadOnly    = "read_only"
	ReasonError       = "error"
	// ReasonUnresponsive is a check that did not finish in time, as on a share whose server is
	// down: such a folder can block whoever reads it instead of failing.
	ReasonUnresponsive = "unresponsive"
)

// Health is what the last check of a volume found.
type Health struct {
	Online bool
	// Reason says why an offline volume is offline.
	Reason string
	// Total and Free are the size of the volume's disk and the bytes free on it; Measured is
	// false when they could not be read.
	Total, Free int64
	Measured    bool
	CheckedAt   time.Time
}

// Room is how many bytes new files may take on the volume: its free space beyond its reserve,
// never below 0. A volume whose space cannot be measured has no known room.
func (health Health) Room(reserve int64) int64 {
	if !health.Measured {
		return 0
	}
	return max(health.Free-reserve, 0)
}

// Sample is one day's measurement of a volume, kept for the usage history.
type Sample struct {
	Day      string // YYYY-MM-DD, in UTC
	VolumeID string
	Total    int64
	Free     int64
	ROM      int64
	Image    int64
	Other    int64
}

// PlatformUsage is how much the ROM files of one platform take.
type PlatformUsage struct {
	Platform string
	Bytes    int64
	Files    int64
}

// Kinds of stored file, by what references them.
const (
	KindROM   = "rom"
	KindImage = "image"
	KindOther = "other"
)

// Placement is where a stored file is recorded to be.
type Placement struct {
	VolumeID string
	// PendingDelete marks a file to delete once its volume is back online.
	PendingDelete bool
}

// Object is a stored file recorded on a volume other than the main one.
type Object struct {
	Key  string
	Size int64
}

// MainSystemReserve is kept free on the main volume beyond its own reserve, so the database
// and logs never run out of room because of a ROM.
const MainSystemReserve int64 = 256 << 20

// EffectiveReserve is the free space new files must leave on a volume: its own reserve, and on
// the main volume also MainSystemReserve.
func (volume Volume) EffectiveReserve() int64 {
	if volume.Main() {
		return volume.Reserve + MainSystemReserve
	}
	return volume.Reserve
}

// VolumeStatus is a volume with what its last health check found.
type VolumeStatus struct {
	Volume Volume
	Health Health
	// Root is the volume's folder (the storage root for the main volume).
	Root string
}

// Room is how many bytes new files may take on the volume.
func (status VolumeStatus) Room() int64 {
	return status.Health.Room(status.Volume.EffectiveReserve())
}

// DrainProgress is how far draining a volume has got.
type DrainProgress struct {
	Moved      int
	MovedBytes int64
	Left       int
	LeftBytes  int64
	// Failed counts files that could not be moved this round, such as ones whose content no
	// longer matches their address; LastError says why the last one failed.
	Failed    int
	LastError string
	// Paused says why draining stopped before the end: "no_room", "offline" or "error".
	Paused string
	// Done is set once nothing is left on the volume.
	Done      bool
	UpdatedAt time.Time
}

// Measurement is what a walk of a volume found: the bytes of the stored files it holds, by kind.
type Measurement struct {
	ROM, Image, Other int64
	Files             int64
	MeasuredAt        time.Time
	// Changes is how many files had been stored on, or removed from, the volume when the walk
	// began.
	Changes uint64
}

// FolderInfo is what a folder offered as a new volume holds.
type FolderInfo struct {
	Exists, Folder, Writable bool
	// Marker is the id of the volume the folder is marked as, or empty; UnreadableMarker is set
	// when a marker is there but cannot be read.
	Marker           string
	UnreadableMarker bool
	// Empty is set when the folder holds nothing but what a fresh disk carries (lost+found and
	// the like).
	Empty bool
}

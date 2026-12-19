// Package dat checks ROM files against the DATs of known good dumps: it imports DATs, verifies
// files against them, and reports how much of each platform's set the library holds.
package dat

import (
	"context"
	"time"

	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// File is an imported, or importing, DAT.
type File struct {
	ID       int64
	Platform string
	Source   datdomain.Source
	Kind     datdomain.Kind
	Name     string
	Version  string
	// SHA256 is the DAT file's own hash, so importing the same DAT again can be skipped.
	SHA256  string
	State   datdomain.State
	Error   string
	Games   int
	Entries int
	Tracks  datdomain.Tracks
	// CreatedBy is the administrator who uploaded it; empty for a libretro DAT.
	CreatedBy  string
	ImportedAt *time.Time
	UpdatedAt  time.Time
	// Reader is the ReaderVersion the DAT was imported with.
	Reader int
}

// ReaderVersion is raised when importing keeps more of a DAT than before, so libretro's DATs
// imported earlier are read again. Version 1 keeps serials.
const ReaderVersion = 1

// ImportGame is a game to store with its files. ID is set once it is stored; a game whose name
// was stored earlier in the same import carries that game's ID, and only its files are added.
type ImportGame struct {
	ID      int64
	Game    datdomain.Game
	Entries []datdomain.Entry
}

// Match is a DAT file entry found by hash, with the game it belongs to.
type Match struct {
	GameID    int64
	GameName  string
	GameFlags []datdomain.Flag
	// Regions are the game's regions, as the DAT names them.
	Regions []string
	Disc    int
	Entry   datdomain.Entry
}

// Track is one track of a disc, as stored.
type Track struct {
	Number int
	Mode   string
	Size   int64
	SHA1   string
	CRC32  string
}

// VerifiableFile is what verifying a ROM file needs to know about it.
type VerifiableFile struct {
	ID       string
	ROMID    string
	ROMTitle string
	// IdentifiedBy is how the ROM was identified; only a ROM named from its filename is renamed
	// from its DAT.
	IdentifiedBy string
	Platform     string
	Format       string
	StoragePath  string
	// Filename is the name the file was uploaded with, or its disc's name.
	Filename string
	Size     int64
	SHA1     string
	CRC32    string
	// Headerless hashes are set once computed, for a file with a header.
	HeaderlessSHA1  string
	HeaderlessCRC32 string
	Tracks          []Track
	// Serial is the serial read from the disc itself; nil until it was looked for.
	Serial *romdomain.DiscSerial
	// The last result, to tell whether it changed.
	Status datdomain.Status
	Game   string
	Flags  []datdomain.Flag
}

// DATIdentity is what a DAT says a ROM is.
type DATIdentity struct {
	Platform string
	Title    string
	// Region is empty when the DAT names none; the ROM's region is then kept.
	Region     string
	Confidence uint8
}

// Verification is the outcome of checking one ROM file.
type Verification struct {
	ROMFileID string
	Status    datdomain.Status
	Game      string
	Flags     []datdomain.Flag
	DATFileID int64
	At        time.Time
	// Regions are the matched game's regions; they are not stored with the result.
	Regions []string
	// HeaderlessSHA1 and HeaderlessCRC32 are stored when not empty.
	HeaderlessSHA1  string
	HeaderlessCRC32 string
	// Serial is stored when not nil; the zero serial records that the disc has none.
	Serial *romdomain.DiscSerial
}

// Repository stores DATs and verification results.
type Repository interface {
	// CreateDATFile stores a DAT about to be imported, as pending, and returns it with its ID.
	CreateDATFile(ctx context.Context, file File) (File, error)
	// StartDATImport marks a pending DAT as importing.
	StartDATImport(ctx context.Context, id int64) error
	// AppendDATGames stores a batch of games of an importing DAT, in one transaction, and sets
	// each new game's ID.
	AppendDATGames(ctx context.Context, fileID int64, games []ImportGame) error
	// ActivateDATFile makes an imported DAT its platform's active one, retiring the one before,
	// in one transaction.
	ActivateDATFile(ctx context.Context, file File) error
	// FailDATFile marks a DAT as failed with why, and deletes its rows.
	FailDATFile(ctx context.Context, id int64, reason string) error
	// TouchDATFile notes that an active DAT was found current.
	TouchDATFile(ctx context.Context, id int64) error
	// DeleteDATFile retires a DAT, so its rows are deleted.
	DeleteDATFile(ctx context.Context, id int64) error
	// DeleteRetiredDATRows deletes up to limit games and files of retired and failed DATs, and
	// reports how many rows went.
	DeleteRetiredDATRows(ctx context.Context, limit int) (int64, error)
	// CleanHalfImports marks DATs left pending or importing by a stopped server as failed.
	CleanHalfImports(ctx context.Context) (int, error)
	ActiveDAT(ctx context.Context, platform string) (*File, error)
	FindDATFile(ctx context.Context, id int64) (*File, error)
	ListDATFiles(ctx context.Context) ([]File, error)
	// NextPendingDAT returns the oldest pending DAT, or nil.
	NextPendingDAT(ctx context.Context) (*File, error)

	FindEntriesBySHA1(ctx context.Context, fileID int64, sha1s []string) ([]Match, error)
	FindEntriesByCRC(ctx context.Context, fileID int64, crc32 string, size int64) ([]Match, error)
	// FindGamesBySerial finds the games with a serial, reduced by rom.SerialKey.
	FindGamesBySerial(ctx context.Context, fileID int64, serial string) ([]Match, error)
	// GameEntries lists a game's files.
	GameEntries(ctx context.Context, gameID int64) ([]datdomain.Entry, error)
	// IdentifyROMFromDAT names a ROM after its DAT game: its platform, title and, when known, its
	// region, marking it identified by the DAT. Only a ROM still identified by its filename
	// changes, so an edit or a metadata fetch made meanwhile is kept; it reports whether it did.
	IdentifyROMFromDAT(ctx context.Context, romID string, identity DATIdentity) (bool, error)
	// MoveGuessedROM moves a ROM still identified by its filename to platform, leaving it named
	// as it is; it reports whether the ROM changed.
	MoveGuessedROM(ctx context.Context, romID, platform string) (bool, error)
	// ROMFileIDs lists the files of a ROM: one, or one per disc.
	ROMFileIDs(ctx context.Context, romID string) ([]string, error)

	// VerifiableFile loads a ROM file with its platform and tracks; nil when it has no ROM.
	VerifiableFile(ctx context.Context, romFileID string) (*VerifiableFile, error)
	SaveVerification(ctx context.Context, verification Verification) error
	// ROMFilesForPlatform pages through the IDs of the ROM files of platform, after the ID given.
	ROMFilesForPlatform(ctx context.Context, platform, after string, limit int) ([]string, error)
	// UncheckedROMFiles pages through the IDs of the ROM files never checked against a DAT,
	// after the ID given.
	UncheckedROMFiles(ctx context.Context, after string, limit int) ([]string, error)
	// PlatformsInUse lists the platforms the library has ROMs on.
	PlatformsInUse(ctx context.Context) ([]string, error)
}

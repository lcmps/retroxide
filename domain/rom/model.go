package rom

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrInvalidROMHash = errors.New("domain: invalid rom hash")

type ROMHash struct {
	SHA256 string
	SHA1   string
	MD5    string
	CRC32  string
}

func (hash ROMHash) MatchesContent(incoming ROMHash) bool {
	return strings.EqualFold(hash.SHA256, incoming.SHA256) &&
		strings.EqualFold(hash.SHA1, incoming.SHA1) &&
		strings.EqualFold(hash.MD5, incoming.MD5) &&
		// Migration 6 used zero as the CRC placeholder for existing ROMs.
		(hash.CRC32 == "00000000" || strings.EqualFold(hash.CRC32, incoming.CRC32))
}

func NewROMHash(sha256, sha1, md5, crc32 string) (ROMHash, error) {
	for _, hash := range []struct {
		name  string
		value string
		size  int
	}{
		{name: "sha256", value: sha256, size: 32},
		{name: "sha1", value: sha1, size: 20},
		{name: "md5", value: md5, size: 16},
		{name: "crc32", value: crc32, size: 4},
	} {
		decoded, err := hex.DecodeString(hash.value)
		if err != nil || len(decoded) != hash.size {
			return ROMHash{}, fmt.Errorf("%w: %s", ErrInvalidROMHash, hash.name)
		}
	}

	return ROMHash{SHA256: sha256, SHA1: sha1, MD5: md5, CRC32: crc32}, nil
}

const (
	IdentifiedByFilename = "retroxide_filename_v1"
	IdentifiedByManual   = "manual"
	// IdentifiedByDAT marks a ROM named after the DAT game its file matched.
	IdentifiedByDAT = "dat"
)

type ROMIdentity struct {
	Title        string
	Platform     string
	Region       *string
	Version      *string
	Publisher    *string
	ReleaseYear  *string
	Genre        *string
	Description  *string
	CoverArtPath *string
	// CoverThumbPath is a small copy of the cover for library grids.
	CoverThumbPath  *string
	TitleScreenPath *string
	ScreenshotPath  *string
	IdentifiedBy    string
	Confidence      uint8
	// Languages names the languages the game can be played in, as the metadata source gives them.
	Languages []string
	// Links are the game's pages in other databases, and its manual.
	Links []ExternalLink
}

// ExternalLink is a page about a game elsewhere: Source names the site (such as igdb or
// wikipedia, or manual for the game's manual) and URL is the page's address.
type ExternalLink struct {
	Source string `json:"source"`
	URL    string `json:"url"`
}

type ROM struct {
	ID         string
	ROMFileID  string
	UploaderID string
	// DiscGroup is the filename key that groups a ROM's discs; nil when never grouped.
	DiscGroup *string
	Identity  ROMIdentity
	// AddedAt is when the ROM was added; nil for ROMs added before this was recorded.
	AddedAt *time.Time
}

// ROMDisc is one disc of a ROM. An empty Filename means the upload's name is unknown.
type ROMDisc struct {
	ROMID     string
	ROMFileID string
	Number    int
	Filename  string
}

type ROMFile struct {
	ID string
	// Hash and Size describe the stored file: the CHD for a CHD image. For a disc kept as
	// separate tracks they describe its manifest, and the tracks carry their own hashes.
	Hash        ROMHash
	Size        uint64
	StoragePath string
	Format      FileFormat
	// DiscIdentity fingerprints a disc's tracks (see DiscIdentity); nil for other files.
	DiscIdentity *string
	// SheetPath keeps the CUE or GDI sheet a disc was uploaded with, also once compressed.
	SheetPath *string
	// CompressRequested asks for a disc kept as tracks to be compressed to CHD.
	CompressRequested bool
	// CompressFailedReason says why the last compression failed, and CompressFailedAt when;
	// both are nil until a compression fails, and cleared when compression is asked again.
	CompressFailedReason *string
	CompressFailedAt     *time.Time
	// DiscSerial is the serial read from the disc itself, such as SLUS-20312; "" when it has
	// none or it was not looked for yet.
	DiscSerial string
	// CHDCheck is how checking a CHD against the hashes stored in it went.
	CHDCheck CHDCheck
}

// CHDCheck is the outcome of checking a CHD against the hashes stored in it; "" for a file that
// is no CHD, or was not checked yet.
type CHDCheck string

const (
	CHDCheckOK CHDCheck = "ok"
	// CHDCheckMismatch is a CHD whose content can be read but is not what it was made from.
	CHDCheckMismatch CHDCheck = "mismatch"
	// CHDCheckRepairing is such a CHD while the hashes stored in it are being corrected.
	CHDCheckRepairing CHDCheck = "repairing"
	// CHDCheckDamaged is a CHD that cannot be read whole.
	CHDCheckDamaged CHDCheck = "damaged"
	// CHDCheckUnavailable is a CHD without a hash, as uncompressed ones are, or of a kind that
	// is not read, such as an older version.
	CHDCheckUnavailable CHDCheck = "unavailable"
)

// ArchiveDisc is a disc to put in a zip of a whole title. Name is the disc's name there, without
// an extension; Filename supplies the extension of a disc that is not kept as tracks. AsTracks
// writes the disc as its sheet and track files, in a folder named Name.
// ArchiveTitle is a title in a zip of many: its discs, in the folder (one per platform) it goes in.
type ArchiveTitle struct {
	Folder string
	Name   string
	Discs  []ArchiveDisc
}

type ArchiveDisc struct {
	ROMFile  ROMFile
	Name     string
	Filename string
	AsTracks bool
}

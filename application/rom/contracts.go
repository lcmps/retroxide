package rom

import (
	"context"
	"errors"
	"io"
	"iter"
	"time"

	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

type Repository interface {
	UpsertROMFile(context.Context, romdomain.ROMFile) (romdomain.ROMFile, error)
	// UpdateROM writes an existing ROM's metadata; a ROM removed since it was loaded is not found.
	UpdateROM(context.Context, romdomain.ROM) error
	// FindDiscTracks returns a disc's tracks in order; none for other files.
	FindDiscTracks(ctx context.Context, romFileID string) ([]romdomain.DiscTrack, error)
	// FindROMFilesByIDs returns the stored files with the given IDs, keyed by ID.
	FindROMFilesByIDs(ctx context.Context, ids []string) (map[string]romdomain.ROMFile, error)
	// SetCHDCheck records how a CHD compares with the hashes stored in it.
	SetCHDCheck(ctx context.Context, romFileID string, check romdomain.CHDCheck) error
	// FindDiscTracksByFileIDs returns each file's tracks in order, keyed by file ID.
	FindDiscTracksByFileIDs(ctx context.Context, ids []string) (map[string][]romdomain.DiscTrack, error)
	// SetCoverThumbnail records a ROM's cover thumbnail, unless its cover has changed since.
	SetCoverThumbnail(ctx context.Context, romID, coverPath, thumbnailPath string) error
	// ListROMsNeedingThumbnails returns up to limit ROMs that have a cover but no thumbnail.
	ListROMsNeedingThumbnails(ctx context.Context, limit int) ([]romdomain.ROM, error)
	// ListROMsWithFiles returns up to limit ROMs ordered by ID that match filter.
	ListROMsWithFiles(ctx context.Context, limit int, filter ROMFilter) ([]romdomain.ROMWithFile, error)
	// CountROMs counts what a listing with filter returns over all its pages.
	CountROMs(ctx context.Context, filter ROMFilter) (uint64, error)
	FindROMByID(context.Context, string) (*romdomain.ROM, error)
	FindROMFileByID(context.Context, string) (*romdomain.ROMFile, error)
	FindROMFileBySHA256(context.Context, string) (*romdomain.ROMFile, error)
	// FindROMIDByUploadID returns the ROM an upload created, or nil while it has none.
	FindROMIDByUploadID(ctx context.Context, uploadID string) (*string, error)
	// ListPlatforms counts ROMs per platform, restricted to one uploader when uploaderID is set.
	ListPlatforms(ctx context.Context, uploaderID *string) ([]PlatformCount, error)
	CountROMsByROMFileID(context.Context, string) (uint64, error)
	HardDeleteROM(context.Context, string, func(string) error) error
	// FindROMDiscs returns a ROM's discs ordered by number.
	FindROMDiscs(ctx context.Context, romID string) ([]romdomain.ROMDisc, error)
	// MergeROMs moves the source's discs, uploads and library entries onto the target and deletes
	// the source; deletePath removes files nothing references afterwards.
	MergeROMs(ctx context.Context, targetID, sourceID string, deletePath func(string) error) error
	// SplitROMDisc moves one disc of a ROM with several onto a new ROM, newROMID.
	SplitROMDisc(ctx context.Context, romID, romFileID, newROMID string) error
	// ReorderROMDiscs numbers the discs in the order of romFileIDs, which must name each once.
	ReorderROMDiscs(ctx context.Context, romID string, romFileIDs []string) error
	// HardDeleteROMDisc removes one disc, and its file unless another ROM has it.
	HardDeleteROMDisc(ctx context.Context, romID, romFileID string, deletePath func(string) error) error
}

// PlatformCount is how many ROMs carry a platform. Platform is the stored value as first seen;
// values differing only in case are counted together.
type PlatformCount struct {
	Platform string
	// Count is the number of games; BIOSCount the number of BIOS files, which every user sees.
	Count     uint64
	BIOSCount uint64
}

// StoredContent is an open, seekable handle on stored bytes; the caller must close it.
type StoredContent struct {
	io.ReadSeekCloser
	Size       int64
	ModifiedAt time.Time
}

// SortField names a listing order. The zero value lists ROMs by ID, the order they were added in
// no particular sense, which is the cheapest to page through.
type SortField string

const (
	SortDefault   SortField = ""
	SortTitle     SortField = "title"
	SortRelease   SortField = "release"
	SortPublisher SortField = "publisher"
	SortGenre     SortField = "genre"
)

// ROMSort orders a listing by Field, ties broken by ID. ROMs without a value for Field come
// last in either direction.
type ROMSort struct {
	Field      SortField
	Descending bool
}

// ROMCursor is the position after which the next page starts: the last ROM's ID and, for a
// sorted listing, its value for the sort field (nil once the listing reached ROMs without one).
type ROMCursor struct {
	ID    string
	Value *string
}

// ROMFilter selects ROMs for listing; nil fields are not applied.
type ROMFilter struct {
	// After returns only ROMs that come after it in Sort order.
	After *ROMCursor
	Sort  ROMSort
	// Platform matches the platform case-insensitively.
	Platform *string
	// UploaderID restricts results to one owner's uploads.
	UploaderID *string
	// Search matches a case-insensitive substring of the title, platform, or ROM ID.
	Search *string
	// Verification keeps ROMs with a disc whose check against its DAT has this status, or
	// "pending" (not checked yet) or "flagged" (matching a flagged game).
	Verification *string
	// Library keeps the ROMs in this library. With UploaderID set, only a library of that user
	// counts, so nobody lists another person's library.
	Library *string
}

// ListRequest holds the optional parameters of a ROM listing.
type ListRequest struct {
	Limit      int
	Cursor     *string
	Platform   *string
	Search     *string
	Identified *bool
	// Verification is a VerificationFilters value.
	Verification *string
	// Library is a library's ID, keeping the ROMs in it.
	Library *string
	// Sort is one of the SortField values; Order is "asc" (the default) or "desc".
	Sort  string
	Order string
}

// Discs writes discs in their download formats and compresses them.
type Discs interface {
	Archive(ctx context.Context, romFile romdomain.ROMFile, base string, out io.Writer) error
	// ArchiveDiscs writes every disc of a title in one zip, with a playlist named after title.
	ArchiveDiscs(ctx context.Context, title string, discs []romdomain.ArchiveDisc, out io.Writer) error
	// ArchiveTitles writes many titles in one zip as titles yields them, then the file note
	// returns, if it returns any text.
	ArchiveTitles(ctx context.Context, titles iter.Seq2[romdomain.ArchiveTitle, error], note func() (name, text string), out io.Writer) error
	ISO(ctx context.Context, romFile romdomain.ROMFile, out io.Writer) error
	RequestCompression(ctx context.Context, romFile romdomain.ROMFile) error
	CanCompressFile(ctx context.Context, romFile romdomain.ROMFile) bool
	// CanRecompressFile reports a CHD that compressing again should make smaller.
	CanRecompressFile(ctx context.Context, romFile romdomain.ROMFile) bool
	// CompressionProgress reports how far along a disc being compressed is (100 while its result
	// is checked), and false for any other disc.
	CompressionProgress(romFileID string) (percent int, running bool)
}

// DownloadFormat names a way to download a ROM.
type DownloadFormat string

const (
	// DownloadFile is the stored file as it is: a cartridge ROM, an ISO, a CHD.
	DownloadFile DownloadFormat = "file"
	// DownloadCHD is a disc's CHD image.
	DownloadCHD DownloadFormat = "chd"
	// DownloadTracks is a zip of a disc's CUE (or GDI) sheet and track files.
	DownloadTracks DownloadFormat = "tracks"
	// DownloadISO is a single-track data disc as an ISO image.
	DownloadISO DownloadFormat = "iso"
	// DownloadAll is a zip of every disc of a title, with a playlist.
	DownloadAll DownloadFormat = "all"
)

// Thumbnailer makes the small cover copies library grids show.
type Thumbnailer interface {
	// Thumbnail returns a small copy of an image, or ErrThumbnailNotSmaller when the image is
	// already small enough to serve as its own thumbnail.
	Thumbnail(content []byte) ([]byte, error)
}

// ErrThumbnailNotSmaller reports that an image needs no smaller copy.
var ErrThumbnailNotSmaller = errors.New("image is already thumbnail-sized")

type Storage interface {
	Write(ctx context.Context, contentAddress string, content []byte) (string, error)
	Read(ctx context.Context, storagePath string) ([]byte, error)
	Open(ctx context.Context, storagePath string) (StoredContent, error)
	Delete(ctx context.Context, storagePath string) error
}

type Audit interface {
	DownloadServed(context.Context, string, string, string, uint64)
}

const (
	MediaTitleScreen = "title_screen"
	MediaScreenshot  = "screenshot"
)

type ScrapeQuery struct {
	Platform string
	SHA1     string
	CRC32    string
	MD5      string
	// Serial is the product code read from a disc itself, if any: it identifies the game of a
	// disc whose hashes nobody lists.
	Serial string
}

// ScrapeResult leaves fields empty when the source had no value; images are validated PNG, JPEG, or WebP bytes.
type ScrapeResult struct {
	Source string
	// Platform is the platform key the source reported (see romdomain.PlatformKeyForName).
	Platform    string
	Title       string
	Region      string
	Publisher   string
	ReleaseYear string
	Genre       string
	Description string
	// Languages names the languages the game can be played in.
	Languages []string
	// Links are the game's pages in other databases, and its manual.
	Links       []romdomain.ExternalLink
	Cover       []byte
	TitleScreen []byte
	Screenshot  []byte
	// CoverFailed says why there is no cover when a service failed, rather than has none, so
	// asking again later may find one.
	CoverFailed error
}

// DetailContext reads what a ROM's page shows about it beyond the ROM itself.
type DetailContext interface {
	// UserDisplayName is how a user is shown: their username, else their email; "" when the
	// user no longer exists.
	UserDisplayName(ctx context.Context, userID string) (string, error)
	// ShelvesWithROM lists userID's shelves that romID is on, by name.
	ShelvesWithROM(ctx context.Context, userID, romID string) ([]ROMShelfDTO, error)
}

// Scraper returns nil, nil when no source recognizes the ROM.
type Scraper interface {
	Scrape(context.Context, ScrapeQuery) (*ScrapeResult, error)
}

// The services covers come from.
const (
	CoverSourceHasheous      = "hasheous"
	CoverSourceLibretro      = "libretro"
	CoverSourceTheGamesDB    = "thegamesdb"
	CoverSourceScreenScraper = "screenscraper"
	CoverSourceWikipedia     = "wikipedia"
)

// CoverOption is a cover a metadata source has of a ROM; Content is a validated PNG, JPEG, or
// WebP image.
type CoverOption struct {
	Source string
	// Region names the release the cover is of, when the source says.
	Region  string
	Content []byte
}

// CoverFinder downloads every cover the metadata sources have of a ROM, the best first. It
// returns none, without an error, when no source knows the ROM. A Scraper may also be one.
type CoverFinder interface {
	CoverOptions(context.Context, ScrapeQuery) ([]CoverOption, error)
}

type API interface {
	List(context.Context, identity.Requester, ListRequest) (ROMListResponseDTO, error)
	Get(context.Context, identity.Requester, string) (ROMDetailDTO, error)
	Update(context.Context, identity.Requester, string, UpdateROMRequest) (ROMDetailDTO, error)
	Delete(context.Context, identity.Requester, string) error
	Download(context.Context, identity.Requester, string) (DownloadOutput, error)
	// DownloadAs downloads a ROM in one of the formats its details list. disc is the number of
	// the disc to download, or 0 for none.
	DownloadAs(ctx context.Context, requester identity.Requester, romID string, format DownloadFormat, disc int) (DownloadOutput, error)
	// RequestCompression asks for a disc kept as tracks to be compressed to CHD; disc 0 asks for
	// every disc of a title that can be.
	RequestCompression(ctx context.Context, requester identity.Requester, romID string, disc int) (ROMDetailDTO, error)
	// RequestCHDRepair asks for the hashes stored in a CHD that does not match them to be
	// corrected; disc 0 is the only disc of a title.
	RequestCHDRepair(ctx context.Context, requester identity.Requester, romID string, disc int) (ROMDetailDTO, error)
	// DownloadFilename returns the name an accessible ROM is downloaded as.
	DownloadFilename(ctx context.Context, requester identity.Requester, romID string, format DownloadFormat, disc int) (string, error)
	UploadCover(context.Context, identity.Requester, string, []byte) (ROMDetailDTO, error)
	OpenCover(context.Context, identity.Requester, string) (Image, error)
	// OpenCoverThumbnail opens the small copy of the cover that library grids show.
	OpenCoverThumbnail(context.Context, identity.Requester, string) (Image, error)
	Scrape(context.Context, identity.Requester, string) (ROMDetailDTO, error)
	// CoverOptions lists the covers the metadata sources have of a ROM, to choose one from.
	CoverOptions(ctx context.Context, requester identity.Requester, romID string) (CoverOptionsResponseDTO, error)
	// OpenCoverOption opens one of the covers CoverOptions listed.
	OpenCoverOption(ctx context.Context, requester identity.Requester, romID, optionID string) (Image, error)
	// ChooseCover makes one of the covers CoverOptions listed the ROM's cover.
	ChooseCover(ctx context.Context, requester identity.Requester, romID, optionID string) (ROMDetailDTO, error)
	OpenMedia(context.Context, identity.Requester, string, string) (Image, error)
	// Platforms lists the platforms of the ROMs the requester can see.
	Platforms(context.Context, identity.Requester) ([]PlatformDTO, error)
	// MergeROM moves the source ROM's discs onto the target and deletes the source.
	MergeROM(ctx context.Context, requester identity.Requester, targetID, sourceID string) (ROMDetailDTO, error)
	// SplitDisc turns a disc into a ROM of its own and returns that ROM.
	SplitDisc(ctx context.Context, requester identity.Requester, romID string, number int) (ROMDetailDTO, error)
	// ReorderDiscs numbers the discs in the order of romFileIDs, which must name each once.
	ReorderDiscs(ctx context.Context, requester identity.Requester, romID string, romFileIDs []string) (ROMDetailDTO, error)
	// RemoveDisc deletes one disc of a ROM that has several; romFileID must be the file now
	// numbered number, or the call is a conflict.
	RemoveDisc(ctx context.Context, requester identity.Requester, romID string, number int, romFileID string) (ROMDetailDTO, error)
	// PlatformCatalog lists every known platform, for choosing one when editing a ROM.
	PlatformCatalog() []PlatformDTO
}

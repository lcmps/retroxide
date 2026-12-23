package rom

import (
	"context"
	"io"
	"time"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

type ROMSummaryDTO struct {
	ROMID    string `json:"rom_id"`
	Title    string `json:"title"`
	Platform string `json:"platform"`
	// PlatformName is the platform's display name.
	PlatformName string  `json:"platform_name"`
	SHA256       string  `json:"sha256"`
	CoverArtURL  *string `json:"cover_art_url"`
	// CoverThumbURL is a small copy of the cover, for grids of many ROMs.
	CoverThumbURL *string `json:"cover_thumb_url"`
	// DiscCount is how many discs the ROM has.
	DiscCount int `json:"disc_count"`
	// Verification is the first disc's check against its platform's DAT; absent until checked.
	Verification string `json:"verification,omitempty" ts:"DatStatus"`
}

type ROMListResponseDTO struct {
	Item       []ROMSummaryDTO `json:"item"`
	NextCursor *string         `json:"next_cursor"`
	// Total is how many ROMs match over all pages; only the first page (no cursor) carries it.
	Total *uint64 `json:"total,omitempty"`
}

// CoverOptionDTO is a cover a metadata source has of a ROM.
type CoverOptionDTO struct {
	// ID names the option when choosing it; it is the start of the image's SHA-256.
	ID string `json:"id"`
	// Source is the service the cover comes from (see CoverSourceHasheous and the others).
	Source string `json:"source" ts:"CoverSource"`
	// Region names the release the cover is of, when the source says.
	Region string `json:"region,omitempty"`
	// URL loads the image; it carries a signed token, so an <img> can show it.
	URL string `json:"url"`
	// Current marks the cover the ROM has now.
	Current bool `json:"current"`
}

// CoverOptionsResponseDTO lists the covers to choose from, the one a scrape would pick first.
type CoverOptionsResponseDTO struct {
	Item []CoverOptionDTO `json:"item"`
}

// ChooseCoverRequest names the cover option to make the ROM's cover.
type ChooseCoverRequest struct {
	OptionID string `json:"option_id"`
}

type ROMDetailDTO struct {
	ROMID          string     `json:"rom_id"`
	Title          string     `json:"title"`
	Platform       string     `json:"platform"`
	PlatformName   string     `json:"platform_name"`
	Region         *string    `json:"region"`
	Version        *string    `json:"version"`
	Publisher      *string    `json:"publisher"`
	ReleaseYear    *string    `json:"release_year"`
	Genre          *string    `json:"genre"`
	Description    *string    `json:"description"`
	CoverArtURL    *string    `json:"cover_art_url"`
	TitleScreenURL *string    `json:"title_screen_url"`
	ScreenshotURL  *string    `json:"screenshot_url"`
	Hash           ROMHashDTO `json:"hash"`
	// Disc describes a CD or GD-ROM image's tracks; absent for other ROMs.
	Disc *DiscDTO `json:"disc,omitempty"`
	// Downloads lists the formats the ROM downloads in, the one it was uploaded in first.
	Downloads []DownloadOptionDTO `json:"downloads,omitempty"`
	// Discs lists every disc in number order; a ROM of one file has one. For a title of several
	// discs, Hash and Disc are the first disc's and Downloads is only the zip of all of them.
	Discs []DiscEntryDTO `json:"discs"`
	// Verification is the check of the ROM's files against its platform's DAT; absent until
	// one was checked. For a title of several discs it is the worst of theirs.
	Verification *VerificationDTO `json:"verification,omitempty"`
	// Languages names the languages the game can be played in, when a source said.
	Languages []string `json:"languages,omitempty"`
	// Links are the game's pages in other databases, and its manual.
	Links []romdomain.ExternalLink `json:"links,omitempty"`
	// AddedAt is when the ROM was added; absent for ROMs added before this was recorded.
	AddedAt *time.Time `json:"added_at,omitempty"`
	// IdentifiedBy says what named the ROM: hasheous, libretro, dat, manual (someone edited it),
	// or the filename (retroxide_filename_v1).
	IdentifiedBy string `json:"identified_by"`
	// Uploader is who added the ROM, given only to someone else looking at it (an administrator).
	Uploader *ROMUploaderDTO `json:"uploader,omitempty"`
	// Shelves are the requester's own shelves the ROM is on.
	Shelves []ROMShelfDTO `json:"shelves,omitempty"`
}

// ROMUploaderDTO names who added a ROM.
type ROMUploaderDTO struct {
	ID string `json:"id"`
	// Name is their username, or their email without one.
	Name string `json:"name"`
}

// ROMShelfDTO is one of the requester's shelves a ROM is on.
type ROMShelfDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// VerificationDATDTO names the DAT a file was checked against.
type VerificationDATDTO struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source" ts:"DatSource"`
	// Tracks is "first" when the DAT lists only a disc's first track, "all" otherwise.
	Tracks string `json:"tracks" ts:"DatTracks"`
}

// FileVerification is the last check of one file against its platform's DAT.
type FileVerification struct {
	Status     string              `json:"status" ts:"DatStatus"`
	Game       string              `json:"dat_game,omitempty"`
	Flags      []string            `json:"flags" ts:"DatFlag"`
	DAT        *VerificationDATDTO `json:"dat,omitempty"`
	VerifiedAt *time.Time          `json:"verified_at,omitempty"`
	// XISO tells an Xbox disc image rebuilt from its game partition alone: no DAT lists one, so
	// it is never verified, and is named from its serial instead.
	XISO bool `json:"xiso,omitempty"`
}

// VerificationDTO is a ROM's check against its platform's DAT.
type VerificationDTO struct {
	FileVerification
	// Tracks repeats the DAT's, for the badge to say "data track verified".
	Tracks string `json:"tracks,omitempty"`
}

// DiscEntryDTO is one disc of a ROM.
type DiscEntryDTO struct {
	Number    int        `json:"number"`
	ROMFileID string     `json:"rom_file_id"`
	Filename  string     `json:"filename"`
	Size      uint64     `json:"size"`
	Hash      ROMHashDTO `json:"hash"`
	// Serial is the product code read from the disc itself, such as SLUS-20312.
	Serial string `json:"serial,omitempty"`
	// CHDCheck is how a CHD compares with the hashes stored in it: ok, mismatch, repairing
	// (a mismatch being corrected), damaged, or unavailable when it stores none. It is absent for other files and until checked.
	CHDCheck string `json:"chd_check,omitempty" ts:"CHDCheck"`
	// Verification is this disc's own check; absent until it was checked.
	Verification *FileVerification `json:"verification,omitempty"`
	// Disc describes a CD or GD-ROM image's tracks; absent for other files.
	Disc      *DiscDTO            `json:"disc,omitempty"`
	Downloads []DownloadOptionDTO `json:"downloads,omitempty"`
}

// DownloadOptionDTO is one format a ROM downloads in.
type DownloadOptionDTO struct {
	Format DownloadFormat `json:"format" ts:"DownloadFormat"`
	// Extension is the downloaded file's: .chd, .iso, .zip (for a disc's sheet and tracks), or
	// the uploaded file's own (.sfc, .gba...).
	Extension string `json:"extension"`
	// Sheet says what a .zip holds: cue or gdi.
	Sheet string `json:"sheet,omitempty" ts:"SheetKind"`
}

// DiscDTO.Format values: a CHD image (CD or DVD), a sheet and track files, or an ISO image kept
// as uploaded.
const (
	DiscFormatCHD    = "chd"
	DiscFormatTracks = "tracks"
	DiscFormatISO    = "iso"
)

// DiscDTO is a disc image's storage and tracks.
type DiscDTO struct {
	// Format is chd for a CHD image (CD or DVD), tracks for a sheet and track files, iso for an
	// ISO image kept as uploaded.
	Format string         `json:"format" ts:"DiscFormat"`
	Tracks []DiscTrackDTO `json:"tracks"`
	// CanCompress says the disc can be compressed to CHD now (it is kept as tracks and has a CUE
	// sheet, or it is an ISO image); CompressionRequested that it is waiting for, or being,
	// compressed.
	CanCompress          bool `json:"can_compress"`
	CompressionRequested bool `json:"compression_requested"`
	// CanRecompress says the disc is a CHD made with weaker settings than this server's, which
	// compressing again should make smaller.
	CanRecompress bool `json:"can_recompress"`
	// CompressionPercent is how far along the disc being compressed is, and 100 while the result
	// is checked; it is absent while the disc waits its turn.
	CompressionPercent *int `json:"compression_percent,omitempty"`
	// CompressionFailed says why the last compression failed, until compression is asked again.
	CompressionFailed *string `json:"compression_failed,omitempty"`
}

// DiscTrackDTO is one track and the hashes of its file, as disc databases list them.
type DiscTrackDTO struct {
	Number int    `json:"number"`
	Mode   string `json:"mode"`
	Size   int64  `json:"size"`
	SHA1   string `json:"sha1"`
	MD5    string `json:"md5"`
	CRC32  string `json:"crc32"`
}

// PlatformDTO is a platform present in the library. Key is the value to filter listings by.
type PlatformDTO struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	ROMCount uint64 `json:"rom_count"`
	// BIOSCount counts the platform's BIOS files; a platform may have BIOS files and no games.
	BIOSCount uint64 `json:"bios_count"`
}

type ROMHashDTO struct {
	SHA256 string `json:"sha256"`
	SHA1   string `json:"sha1"`
	MD5    string `json:"md5"`
	CRC32  string `json:"crc32"`
}

// UpdateROMRequest replaces a ROM's metadata. Title and platform are required; a null region or
// version clears it. Publisher, release year, genre, and description are left unchanged when omitted
// and cleared when empty.
type UpdateROMRequest struct {
	Title       string  `json:"title"`
	Platform    string  `json:"platform"`
	Region      *string `json:"region"`
	Version     *string `json:"version"`
	Publisher   *string `json:"publisher,omitempty"`
	ReleaseYear *string `json:"release_year,omitempty"`
	Genre       *string `json:"genre,omitempty"`
	Description *string `json:"description,omitempty"`
}

// DownloadOutput streams a ROM file. The caller must close Content and should call Served
// once the body, or a range of it, has actually been sent.
type DownloadOutput struct {
	Filename string
	MIMEType string
	SHA256   string
	Content  StoredContent
	// Archive, when set instead of Content, writes the download (a zip of a disc's sheet and
	// tracks) as it goes; its size is not known up front.
	Archive func(io.Writer) error
	// Served records the download in the audit log with the number of body bytes sent.
	Served func(ctx context.Context, bytesSent int64)
}

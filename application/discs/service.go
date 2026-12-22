package discs

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	jobsdomain "github.com/lcmps/retroxide/domain/jobs"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/live"
	"github.com/lcmps/retroxide/application/rom"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// Repository stores ROM files and their discs.
type Repository interface {
	FindROMFileByID(context.Context, string) (*romdomain.ROMFile, error)
	FindROMFileBySHA256(context.Context, string) (*romdomain.ROMFile, error)
	FindROMFileByDiscIdentity(context.Context, string) (*romdomain.ROMFile, error)
	UpsertROMFile(context.Context, romdomain.ROMFile) (romdomain.ROMFile, error)
	FindDiscTracks(context.Context, string) ([]romdomain.DiscTrack, error)
	SaveDisc(ctx context.Context, romFileID string, format romdomain.FileFormat, identity *string, tracks []romdomain.DiscTrack) error
	ListROMFilesByFormat(ctx context.Context, format romdomain.FileFormat, limit int) ([]romdomain.ROMFile, error)
	SetCHDCheck(ctx context.Context, romFileID string, check romdomain.CHDCheck) error
	ListCompressionRequests(ctx context.Context, limit int) ([]romdomain.ROMFile, error)
	SetCompressRequested(ctx context.Context, romFileID string, requested bool) error
	// SetCompressionFailed drops a disc's compression request and records why it failed.
	SetCompressionFailed(ctx context.Context, romFileID, reason string, at time.Time) error
	ReplaceROMFileContent(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat) error
	// ReplaceROMFileDisc points a ROM file at new stored content in format and records its disc
	// identity and tracks, all at once.
	ReplaceROMFileDisc(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat, identity string, tracks []romdomain.DiscTrack) error
	// AdoptDiscFile makes the uploaded file sourceID the content of targetID, the same disc
	// stored before, and forgets sourceID; tracks, if given, replace targetID's, with identity.
	AdoptDiscFile(ctx context.Context, targetID, sourceID string, format romdomain.FileFormat, identity *string, tracks []romdomain.DiscTrack) error
	// ListDiscsHeldTwice finds discs stored in two files.
	ListDiscsHeldTwice(ctx context.Context) ([]romdomain.HeldTwice, error)
	// MergeDiscFiles moves everything using dropID onto keepID, the same disc, forgets dropID,
	// and returns the storage paths it held.
	MergeDiscFiles(ctx context.Context, keepID, dropID string) ([]string, error)
	// ReferencedStoragePaths reports which of paths anything still refers to.
	ReferencedStoragePaths(ctx context.Context, paths []string) (map[string]bool, error)
	// FindROMFilePlatform returns the platform of a ROM using the file, or "" when none does.
	FindROMFilePlatform(ctx context.Context, romFileID string) (string, error)
}

// Storage holds stored files, addressed by content.
type Storage interface {
	Write(ctx context.Context, contentAddress string, content []byte) (string, error)
	Read(ctx context.Context, storagePath string) ([]byte, error)
	Open(ctx context.Context, storagePath string) (rom.StoredContent, error)
	LocalPath(storagePath string) (string, error)
	WorkDir() (string, error)
	Adopt(ctx context.Context, path, contentAddress string) (string, error)
	Delete(ctx context.Context, storagePath string) error
}

// readerAt returns random access to opened stored content, which local storage offers.
func readerAt(content rom.StoredContent) (io.ReaderAt, error) {
	if reader, ok := content.ReadSeekCloser.(io.ReaderAt); ok {
		return reader, nil
	}
	return nil, errors.New("discs: stored content does not support random access")
}

// Hasher computes the hash bundle that identifies content.
type Hasher interface {
	NewDigest() romdomain.Digest
}

// Images reads CHD images.
type Images interface {
	// Inspect returns the tracks of the CHD in content, hashed as their track files, naming them
	// after base; ok is false when the content is not a CD or GD-ROM CHD.
	Inspect(ctx context.Context, content io.ReaderAt, size int64, base string) (tracks []romdomain.DiscTrack, ok bool, err error)
	// Extract writes the CHD's sheet and track files, named after base, through add.
	Extract(ctx context.Context, content io.ReaderAt, size int64, base string, add AddFile) error
	// WriteTrack writes the file of track number of the CHD in content.
	WriteTrack(ctx context.Context, content io.ReaderAt, size int64, number int, out io.Writer) error
	// InspectDVD returns the ISO image the DVD CHD in content holds as a disc's one track (see
	// romdomain.ISOTrack), hashed as the ISO; ok is false when the content is not a DVD CHD.
	InspectDVD(ctx context.Context, content io.ReaderAt, size int64) (track romdomain.DiscTrack, ok bool, err error)
	// WriteDVD writes the ISO image the DVD CHD in content holds.
	WriteDVD(ctx context.Context, content io.ReaderAt, size int64, out io.Writer) error
	// Sectors reads single sectors of the CD or DVD CHD in content; ok is false for anything
	// else, a GD-ROM included.
	Sectors(content io.ReaderAt, size int64) (sectors SectorReader, ok bool, err error)
	// WeaklyCompressed reports a CD or DVD CHD compressed without LZMA, the strongest codec.
	WeaklyCompressed(content io.ReaderAt, size int64) (bool, error)
	// Check compares the content of the CHD in content, of any kind, with the hashes stored in
	// it; "" when the content is not a CHD.
	Check(ctx context.Context, content io.ReaderAt, size int64) (romdomain.CHDCheck, error)
	// Scan reads a CHD once for what Check, Inspect and InspectDVD tell of it. A file that is no
	// CHD gives the zero DiscScan.
	Scan(ctx context.Context, content io.ReaderAt, size int64, base string) (DiscScan, error)
	// WriteRepaired writes the CHD in content with the hashes stored in it corrected to those
	// of its content, which has to be readable whole.
	WriteRepaired(ctx context.Context, content io.ReaderAt, size int64, out io.Writer) error
}

// DiscScan is what reading a CHD once tells of it.
type DiscScan struct {
	// Check is as Images.Check returns it.
	Check romdomain.CHDCheck
	// Format is FormatCHD for a CD or GD-ROM, with its tracks, FormatDVD for a DVD, with its
	// ISO image as its one track, and "" for anything else, a CHD that cannot be read included.
	Format romdomain.FileFormat
	Tracks []romdomain.DiscTrack
	// ReadErr says why a CD or DVD CHD could not be read.
	ReadErr error
}

// AddFile adds a file of size bytes, written by write, to an archive.
type AddFile func(name string, size int64, write func(io.Writer) error) error

// Compressor makes CHD images. It is optional: a service without one does not compress.
type Compressor interface {
	// Compress makes a CHD at output from the CUE sheet at sheetPath and its track files beside
	// it, telling progress how many bytes of the disc are done.
	Compress(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) error
}

// DVDCompressor is a Compressor that also makes DVD CHDs from ISO images, as chdman createdvd
// does: the CHD PlayStation 2 and PSP emulators read.
type DVDCompressor interface {
	// CompressDVD makes a CHD at output from the ISO image at isoPath, telling progress how many
	// bytes of the image are done.
	CompressDVD(ctx context.Context, isoPath, output string, progress func(done, total uint64)) error
}

// Service indexes, assembles, compresses, and archives discs.
type Service struct {
	repository Repository
	storage    Storage
	hasher     Hasher
	images     Images
	compressor Compressor

	// Discs compress one at a time, so running describes the one under way, if any.
	progressLock sync.RWMutex
	running      *compression

	// compressible remembers, per sheet (by its content-addressed storage key), whether a disc
	// kept as tracks can be compressed. A stored sheet never changes, so the answer is read once
	// rather than from disk on every view of the ROM's page.
	compressible sync.Map
	// recompressible remembers the same of each CHD, by its storage key.
	recompressible sync.Map

	events audit.Recorder
	names  CompressionNames
	// changed is told of each disc whose tracks were read or rewritten.
	changed func(ctx context.Context, romFileID string)
	// publisher tells open pages how a compression moves along.
	publisher live.Publisher
}

// WithLive tells publisher how each compression moves along, for the jobs page and the disc's.
func (service *Service) WithLive(publisher live.Publisher) *Service {
	service.publisher = publisher
	return service
}

func (service *Service) announce(romFileID string, extra ...string) {
	if service.publisher != nil && romFileID != "" {
		service.publisher.Publish(append([]string{live.TopicJobs, live.File(romFileID)}, extra...)...)
	}
}

// OnDiscChanged calls changed for each disc indexed after its upload, or compressed, so it can
// be checked again.
func (service *Service) OnDiscChanged(changed func(ctx context.Context, romFileID string)) *Service {
	service.changed = changed
	return service
}

func (service *Service) discChanged(ctx context.Context, romFileID string) {
	if service.changed != nil {
		service.changed(ctx, romFileID)
	}
}

// CompressionNames names the ROM a disc being compressed belongs to, for its events.
type CompressionNames interface {
	DescribeCompression(ctx context.Context, romFileID string, state jobsdomain.State) (jobsdomain.Item, error)
}

// WithAudit records each compression that finishes or fails, named through names.
func (service *Service) WithAudit(recorder audit.Recorder, names CompressionNames) *Service {
	service.events, service.names = recorder, names
	return service
}

func NewService(repository Repository, storage Storage, hasher Hasher, images Images, compressor Compressor) *Service {
	return &Service{repository: repository, storage: storage, hasher: hasher, images: images, compressor: compressor}
}

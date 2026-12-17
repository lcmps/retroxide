package discs

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	"io"
	"iter"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/klauspost/compress/flate"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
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
	ListCompressionRequests(ctx context.Context, limit int) ([]romdomain.ROMFile, error)
	SetCompressRequested(ctx context.Context, romFileID string, requested bool) error
	// SetCompressionFailed drops a disc's compression request and records why it failed.
	SetCompressionFailed(ctx context.Context, romFileID, reason string, at time.Time) error
	ReplaceROMFileContent(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat) error
	// ReplaceROMFileDisc points a ROM file at new stored content in format and records its disc
	// identity and tracks, all at once.
	ReplaceROMFileDisc(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat, identity string, tracks []romdomain.DiscTrack) error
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

	events audit.Recorder
	names  CompressionNames
	// changed is told of each disc whose tracks were read or rewritten.
	changed func(ctx context.Context, romFileID string)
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

// recordCompression records a disc's compression finishing (err nil) or failing.
func (service *Service) recordCompression(ctx context.Context, before romdomain.ROMFile, err error) {
	if service.events == nil {
		return
	}
	event := auditdomain.Event{ActorKind: auditdomain.ActorSystem, TargetType: auditdomain.TargetROMFile, TargetID: before.ID}
	if service.names != nil {
		if item, nameErr := service.names.DescribeCompression(ctx, before.ID, jobsdomain.StateFailed); nameErr == nil && item.ROMID != "" {
			event.TargetType, event.TargetID, event.TargetName = auditdomain.TargetROM, item.ROMID, item.ROMTitle
		}
	}
	details := map[string]any{"rom_file_id": before.ID}
	if err != nil {
		event.Action = auditdomain.ActionDiscCompressionFailed
		details["reason"] = truncateReason(err.Error(), 300)
	} else {
		event.Action = auditdomain.ActionDiscCompressed
		details["bytes_before"] = before.Size
		if after, findErr := service.repository.FindROMFileByID(ctx, before.ID); findErr == nil && after != nil {
			details["bytes_after"] = after.Size
			if before.Size > after.Size {
				details["bytes_saved"] = before.Size - after.Size
			} else {
				details["bytes_saved"] = 0
			}
		}
	}
	event.Details = details
	service.events.Record(ctx, event)
}

func NewService(repository Repository, storage Storage, hasher Hasher, images Images, compressor Compressor) *Service {
	return &Service{repository: repository, storage: storage, hasher: hasher, images: images, compressor: compressor}
}

// CanCompress reports whether discs are compressed to CHD.
func (service *Service) CanCompress() bool { return service.compressor != nil }

// CompressionProgress reports how far along a disc being compressed is, and false for any other
// disc. 100 means compressing is done and the result is being checked; compressing itself reports
// at most 99, so a full bar is never left unexplained. It is kept in memory: after a restart a
// disc starts over, and only the request survives.
func (service *Service) CompressionProgress(romFileID string) (int, bool) {
	service.progressLock.RLock()
	defer service.progressLock.RUnlock()
	if romFileID == "" || service.running == nil || service.running.romFileID != romFileID {
		return 0, false
	}
	return service.running.percent, true
}

// Compressing reports the disc being compressed and how far along it is, if any.
func (service *Service) Compressing() (romFileID string, percent int, ok bool) {
	service.progressLock.RLock()
	defer service.progressLock.RUnlock()
	if service.running == nil {
		return "", 0, false
	}
	return service.running.romFileID, service.running.percent, true
}

// compression is a disc being compressed. cancel stops it, and cancelled records that an
// administrator did so, which is not a failure.
type compression struct {
	romFileID string
	percent   int
	cancel    context.CancelFunc
	cancelled bool
}

// setCompressionProgress records how far along romFileID is, or with "", that none is running.
func (service *Service) setCompressionProgress(romFileID string, percent int) {
	service.progressLock.Lock()
	defer service.progressLock.Unlock()
	switch {
	case romFileID == "":
		service.running = nil
	case service.running == nil || service.running.romFileID != romFileID:
		service.running = &compression{romFileID: romFileID, percent: percent}
	default:
		service.running.percent = percent
	}
}

// startCompression registers the disc CompressPending is about to compress, so it can be
// cancelled from the moment it is picked.
func (service *Service) startCompression(romFileID string, cancel context.CancelFunc) *compression {
	service.progressLock.Lock()
	defer service.progressLock.Unlock()
	service.running = &compression{romFileID: romFileID, cancel: cancel}
	return service.running
}

// wasCancelled reports whether an administrator cancelled job.
func (service *Service) wasCancelled(job *compression) bool {
	service.progressLock.RLock()
	defer service.progressLock.RUnlock()
	return job.cancelled
}

// cancelRunning stops romFileID if it is being compressed, and reports whether it was.
func (service *Service) cancelRunning(romFileID string) bool {
	service.progressLock.Lock()
	defer service.progressLock.Unlock()
	if service.running == nil || service.running.romFileID != romFileID || service.running.cancel == nil {
		return false
	}
	service.running.cancelled = true
	service.running.cancel()
	return true
}

// CancelCompression stops a disc being compressed, or drops its request if it is waiting.
func (service *Service) CancelCompression(ctx context.Context, romFileID string) (jobsdomain.CancelOutcome, error) {
	if service.cancelRunning(romFileID) {
		return jobsdomain.CancelStopping, nil
	}
	file, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil {
		return "", err
	}
	if file == nil {
		return "", fault.NotFound()
	}
	if file.CompressRequested {
		if err := service.repository.SetCompressRequested(ctx, romFileID, false); err != nil {
			return "", err
		}
		// It may have been picked between the first look and dropping the request.
		if service.cancelRunning(romFileID) {
			return jobsdomain.CancelStopping, nil
		}
		return jobsdomain.CancelCancelled, nil
	}
	if file.Format == romdomain.FormatCHD || file.Format == romdomain.FormatDVD {
		return jobsdomain.CancelCompleted, nil
	}
	return "", fault.NotFound()
}

// compressedPercent is how far along compressing done of total bytes is, short of the check.
func compressedPercent(done, total uint64) int {
	if total == 0 {
		return 0
	}
	return int(min(99, done*100/total))
}

// dvdCompressor returns the compressor if it also makes DVD CHDs.
func (service *Service) dvdCompressor() (DVDCompressor, bool) {
	compressor, ok := service.compressor.(DVDCompressor)
	return compressor, ok
}

// CanCompressFile reports whether this disc can be compressed: it is kept as tracks and is not a
// GD-ROM, which stays as uploaded since the compressor does not make GD-ROM CHDs, or it is an
// ISO image, which becomes a CD or DVD CHD (see ISOMedia). A file that cannot be read means no,
// so that a ROM's page does not fail over it.
func (service *Service) CanCompressFile(ctx context.Context, romFile romdomain.ROMFile) bool {
	if service.compressor == nil {
		return false
	}
	if romFile.Format == romdomain.FormatFile {
		_, ok := service.ISOMedia(ctx, romFile)
		return ok
	}
	if romFile.Format != romdomain.FormatTracks {
		return false
	}
	key := sheetPath(romFile)
	if known, ok := service.compressible.Load(key); ok {
		return known.(bool)
	}
	sheet, err := service.storage.Read(ctx, key)
	if err != nil {
		// Not remembered: the next view tries the disk again.
		slog.WarnContext(ctx, "could not read a disc's sheet", "rom_file_id", romFile.ID, "error", err)
		return false
	}
	compressible := compressibleSheet(sheet)
	service.compressible.Store(key, compressible)
	return compressible
}

// IsISOImage reports whether a file kept as uploaded is an ISO image: whole 2048-byte sectors,
// with an ISO 9660 or UDF volume descriptor where sector 16 begins, as every data CD and DVD
// (a PlayStation 2 or PSP game's among them) has. A cartridge ROM has no such descriptor.
func (service *Service) IsISOImage(ctx context.Context, romFile romdomain.ROMFile) bool {
	_, ok := service.readISO(ctx, romFile)
	return ok
}

// maxVolumeDescriptors bounds how many sectors of volume descriptors are read, far more than
// any disc has.
const maxVolumeDescriptors = 32

// readISO reports whether a file kept as uploaded is an ISO image (see IsISOImage), and if so
// whether it has a UDF file system.
func (service *Service) readISO(ctx context.Context, romFile romdomain.ROMFile) (udf, ok bool) {
	const descriptorOffset = romdomain.VolumeDescriptorSector * romdomain.ISOSectorBytes
	if romFile.Format != romdomain.FormatFile || romFile.Size <= descriptorOffset || romFile.Size%romdomain.ISOSectorBytes != 0 {
		return false, false
	}
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		slog.WarnContext(ctx, "could not open a stored file", "rom_file_id", romFile.ID, "error", err)
		return false, false
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return false, false
	}
	descriptors := make([]byte, min(int64(maxVolumeDescriptors*romdomain.ISOSectorBytes), int64(romFile.Size)-descriptorOffset))
	read, err := random.ReadAt(descriptors, descriptorOffset)
	if read < 6 {
		return false, false
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, false
	}
	descriptors = descriptors[:read]
	standard := string(descriptors[1:6])
	if standard != "CD001" && standard != "BEA01" {
		return false, false
	}
	return romdomain.VolumeDescriptorsHaveUDF(descriptors), true
}

// ISOMedia returns the CHD an ISO image is compressed to, following romdomain.ISOMedia for the
// platform of its ROM and whether the image has UDF; ok is false for a file that is not an ISO image, or one that is to be a
// DVD when the compressor makes only CDs.
func (service *Service) ISOMedia(ctx context.Context, romFile romdomain.ROMFile) (romdomain.DiscMedia, bool) {
	if service.compressor == nil {
		return "", false
	}
	udf, ok := service.readISO(ctx, romFile)
	if !ok {
		return "", false
	}
	platform, err := service.repository.FindROMFilePlatform(ctx, romFile.ID)
	if err != nil {
		slog.WarnContext(ctx, "could not find a file's platform", "rom_file_id", romFile.ID, "error", err)
		return "", false
	}
	media := romdomain.ISOMedia(platform, int64(romFile.Size), udf)
	if _, ok := service.dvdCompressor(); media == romdomain.MediaDVD && !ok {
		return "", false
	}
	return media, true
}

// Index inspects a newly stored (or not yet inspected) file: a CD or GD-ROM CHD gets its tracks
// and disc identity recorded, so its tracks' hashes can identify it, and a DVD CHD the ISO it
// holds; anything else is marked a plain file. A disc the library already holds, in any form
// (an ISO held as a DVD CHD among them), is reported as a duplicate.
func (service *Service) Index(ctx context.Context, romFile romdomain.ROMFile, base string) error {
	if romFile.Format != romdomain.FormatFile && romFile.Format != romdomain.FormatPending {
		return nil
	}
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return err
	}
	tracks, ok, err := service.images.Inspect(ctx, random, content.Size, base)
	if err != nil {
		// A damaged or unsupported CHD stays a plain file: it can still be downloaded.
		slog.WarnContext(ctx, "could not read disc image", "rom_file_id", romFile.ID, "error", err)
		ok = false
	}
	format := romdomain.FormatCHD
	if !ok {
		track, dvd, err := service.images.InspectDVD(ctx, random, content.Size)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.WarnContext(ctx, "could not read DVD image", "rom_file_id", romFile.ID, "error", err)
			dvd = false
		}
		if !dvd {
			if content.Size > 0 && content.Size%romdomain.ISOSectorBytes == 0 {
				// An ISO whose CHD the library holds is that disc again.
				if err := service.refuseHeldISO(ctx, romFile.ID, content.Size, romFile.Hash); err != nil {
					return err
				}
			}
			return service.repository.SaveDisc(ctx, romFile.ID, romdomain.FormatFile, nil, nil)
		}
		format, tracks = romdomain.FormatDVD, []romdomain.DiscTrack{track}
	}
	identity := romdomain.DiscIdentity(tracks)
	if existing, err := service.repository.FindROMFileByDiscIdentity(ctx, identity); err != nil {
		return err
	} else if existing != nil && existing.ID != romFile.ID {
		return fault.ROMAlreadyExists(existing.ID, identity)
	}
	if err := service.repository.SaveDisc(ctx, romFile.ID, format, &identity, tracks); err != nil {
		if fault.IsCode(err, fault.CodeConflict) {
			existing, _ := service.repository.FindROMFileByDiscIdentity(ctx, identity)
			if existing != nil {
				return fault.ROMAlreadyExists(existing.ID, identity)
			}
		}
		return err
	}
	return nil
}

// Part is one uploaded file of a disc.
type Part struct {
	Name        string
	StoragePath string
	Size        int64
	Hash        romdomain.ROMHash
}

// Assemble records a disc uploaded as its sheet and track files, and asks for it to be
// compressed when compress is set. Every track is stored as a file of its own (a file holding
// several tracks is split), each remembering the file it came from, and the sheet is kept as
// uploaded: downloading the disc gives back exactly the files that were uploaded. The disc is
// checked against the library by its identity, so a disc stored before as a CHD is found too.
func (service *Service) Assemble(ctx context.Context, sheetName, sheetText string, parts []Part, compress bool) (romdomain.ROMFile, error) {
	if compress && service.compressor == nil {
		return romdomain.ROMFile{}, ErrNoCompressor
	}
	kind, ok := SheetKindFor(sheetName)
	if !ok {
		return romdomain.ROMFile{}, fault.Validation("a disc's sheet must be a .cue or .gdi file")
	}
	// A GD-ROM is kept as uploaded rather than refused for having asked for compression.
	compress = compress && compressibleSheet([]byte(sheetText))
	sheet, err := ParseSheet(kind, sheetText)
	if err != nil {
		return romdomain.ROMFile{}, err
	}
	byName := make(map[string]Part, len(parts))
	sizes := make(map[string]int64, len(parts))
	for _, part := range parts {
		byName[part.Name] = part
		sizes[part.Name] = part.Size
	}
	for _, name := range sheet.Files() {
		if _, ok := byName[name]; !ok {
			return romdomain.ROMFile{}, fault.Validation(fmt.Sprintf("the sheet needs %q, which was not uploaded", name))
		}
	}
	if len(parts) != len(sheet.Files()) {
		return romdomain.ROMFile{}, fault.Validation("every uploaded file must be named in the sheet")
	}
	spans, err := sheet.Layout(sizes)
	if err != nil {
		return romdomain.ROMFile{}, err
	}
	tracks := make([]romdomain.DiscTrack, len(spans))
	for index, span := range spans {
		part := byName[span.Track.File]
		track := romdomain.DiscTrack{
			Number: span.Track.Number, Mode: span.Track.Mode, SectorBytes: span.Track.SectorBytes,
			Frames: int(span.Length / int64(span.Track.SectorBytes)), Pregap: span.Track.Pregap,
			PregapStored: span.Track.PregapStored, Postgap: span.Track.Postgap, Size: span.Length,
			Filename: span.Track.File,
		}
		storagePath := part.StoragePath
		if span.Offset == 0 && span.Length == part.Size {
			track.Hash = part.Hash
		} else if track.Hash, storagePath, err = service.splitTrack(ctx, part.StoragePath, span.Offset, span.Length); err != nil {
			// The track is part of a larger file: it is stored alone, and joined back on download.
			return romdomain.ROMFile{}, err
		}
		track.StoragePath = &storagePath
		tracks[index] = track
	}
	identity := romdomain.DiscIdentity(tracks)
	if existing, err := service.repository.FindROMFileByDiscIdentity(ctx, identity); err != nil {
		return romdomain.ROMFile{}, err
	} else if existing != nil {
		return romdomain.ROMFile{}, fault.ROMAlreadyExists(existing.ID, identity)
	}
	sheetSum := sha256.Sum256([]byte(sheetText))
	sheetPath, err := service.storage.Write(ctx, hex.EncodeToString(sheetSum[:]), []byte(sheetText))
	if err != nil {
		return romdomain.ROMFile{}, err
	}
	// A disc kept as tracks is identified by its identity; its hashes are those of its manifest.
	manifest := service.hasher.NewDigest()
	for _, track := range tracks {
		fmt.Fprintf(manifest, "%d %s %d %s\n", track.Number, track.Mode, track.Size, track.Hash.SHA1)
	}
	hash, err := manifest.Sum()
	if err != nil {
		return romdomain.ROMFile{}, fault.Internal(err)
	}
	hash.SHA256 = identity
	var total int64
	for _, track := range tracks {
		total += track.Size
	}
	romFile, err := service.repository.UpsertROMFile(ctx, romdomain.ROMFile{
		ID: "rf_" + identity, Hash: hash, Size: uint64(total), StoragePath: sheetPath, Format: romdomain.FormatTracks,
		SheetPath: &sheetPath, CompressRequested: compress,
	})
	if err != nil {
		return romdomain.ROMFile{}, err
	}
	if err := service.repository.SaveDisc(ctx, romFile.ID, romdomain.FormatTracks, &identity, tracks); err != nil {
		return romdomain.ROMFile{}, err
	}
	romFile.Format, romFile.DiscIdentity = romdomain.FormatTracks, &identity
	return romFile, nil
}

// splitTrack stores bytes [offset, offset+length) of a stored file as a file of its own.
func (service *Service) splitTrack(ctx context.Context, storagePath string, offset, length int64) (romdomain.ROMHash, string, error) {
	source, err := service.storage.Open(ctx, storagePath)
	if err != nil {
		return romdomain.ROMHash{}, "", err
	}
	defer source.Close()
	work, err := service.storage.WorkDir()
	if err != nil {
		return romdomain.ROMHash{}, "", err
	}
	defer os.RemoveAll(work)
	path := filepath.Join(work, "track")
	file, err := os.Create(path)
	if err != nil {
		return romdomain.ROMHash{}, "", err
	}
	digest := service.hasher.NewDigest()
	random, err := readerAt(source)
	if err != nil {
		file.Close()
		return romdomain.ROMHash{}, "", err
	}
	_, copyErr := io.Copy(io.MultiWriter(file, digest), io.NewSectionReader(random, offset, length))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		return romdomain.ROMHash{}, "", err
	}
	hash, err := digest.Sum()
	if err != nil {
		return romdomain.ROMHash{}, "", fault.Internal(err)
	}
	key, err := service.storage.Adopt(ctx, path, hash.SHA256)
	return hash, key, err
}

// splitTrackName names a split track file as Redump (and chdman) do.
func splitTrackName(base string, tracks, number int) string {
	if tracks >= 10 {
		return fmt.Sprintf("%s (Track %02d).bin", base, number)
	}
	return fmt.Sprintf("%s (Track %d).bin", base, number)
}

// cueFor writes a CUE sheet with one file per track.
func cueFor(tracks []romdomain.DiscTrack) string {
	var sheet strings.Builder
	for _, track := range tracks {
		fmt.Fprintf(&sheet, "FILE \"%s\" BINARY\n  TRACK %02d %s\n", track.Filename, track.Number, track.Mode)
		switch {
		case track.Pregap > 0 && !track.PregapStored:
			fmt.Fprintf(&sheet, "    PREGAP %s\n    INDEX 01 00:00:00\n", msf(track.Pregap))
		case track.Pregap > 0:
			fmt.Fprintf(&sheet, "    INDEX 00 00:00:00\n    INDEX 01 %s\n", msf(track.Pregap))
		default:
			sheet.WriteString("    INDEX 01 00:00:00\n")
		}
		if track.Postgap > 0 {
			fmt.Fprintf(&sheet, "    POSTGAP %s\n", msf(track.Postgap))
		}
	}
	return sheet.String()
}

func msf(frames int) string {
	return fmt.Sprintf("%02d:%02d:%02d", frames/4500, frames/75%60, frames%75)
}

// ErrNotCompressible reports a file that is neither a disc kept as tracks nor an ISO image.
var ErrNotCompressible = errors.New("discs: not a disc kept as separate tracks or an ISO image")

// Compress turns a disc kept as tracks into a CD CHD, or an ISO image into a DVD CHD. The CHD
// replaces the tracks (or the ISO) only once reading it back gives every track's (or the ISO's)
// exact hashes; the files it replaces are then left for the storage sweep to remove.
func (service *Service) Compress(ctx context.Context, romFileID string) error {
	if service.compressor == nil {
		return errors.New("discs: this server cannot compress discs")
	}
	romFile, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil {
		return err
	}
	if romFile != nil && romFile.Format == romdomain.FormatFile {
		return service.compressISO(ctx, *romFile)
	}
	if romFile == nil || romFile.Format != romdomain.FormatTracks {
		return ErrNotCompressible
	}
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return err
	}
	sheet, err := service.storage.Read(ctx, sheetPath(*romFile))
	if err != nil {
		return err
	}
	if !compressibleSheet(sheet) {
		return ErrNotCompressible
	}
	service.setCompressionProgress(romFile.ID, 0)
	defer service.setCompressionProgress("", 0)
	work, err := service.storage.WorkDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	// The compressor reads one file per track, so the sheet is rewritten for the stored track
	// files (the uploaded sheet may name one file for several tracks).
	workTracks := make([]romdomain.DiscTrack, len(tracks))
	for index, track := range tracks {
		if track.StoragePath == nil {
			return fmt.Errorf("discs: track %d has no stored file", track.Number)
		}
		source, err := service.storage.LocalPath(*track.StoragePath)
		if err != nil {
			return err
		}
		track.Filename = splitTrackName("disc", len(tracks), track.Number)
		workTracks[index] = track
		// A hard link costs nothing; the compressor only reads the tracks.
		if err := os.Link(source, filepath.Join(work, track.Filename)); err != nil {
			if err := copyFile(source, filepath.Join(work, track.Filename)); err != nil {
				return err
			}
		}
	}
	sheetFile := filepath.Join(work, "disc.cue")
	if err := os.WriteFile(sheetFile, []byte(cueFor(workTracks)), 0o600); err != nil {
		return err
	}
	output := filepath.Join(work, "disc.chd")
	report := func(done, total uint64) {
		service.setCompressionProgress(romFile.ID, compressedPercent(done, total))
	}
	if err := service.compressor.Compress(ctx, sheetFile, output, report); err != nil {
		return err
	}
	service.setCompressionProgress(romFile.ID, 100)

	chd, err := os.Open(output)
	if err != nil {
		return err
	}
	defer chd.Close()
	info, err := chd.Stat()
	if err != nil {
		return err
	}
	readBack, ok, err := service.images.Inspect(ctx, chd, info.Size(), "disc")
	if err != nil || !ok {
		return fmt.Errorf("discs: the compressed CHD cannot be read back: %v", err)
	}
	if romdomain.DiscIdentity(readBack) != *romFile.DiscIdentity {
		return fmt.Errorf("discs: the compressed CHD does not reproduce the tracks exactly; keeping them")
	}
	digest := service.hasher.NewDigest()
	if _, err := io.Copy(digest, io.NewSectionReader(chd, 0, info.Size())); err != nil {
		return err
	}
	hash, err := digest.Sum()
	if err != nil {
		return fault.Internal(err)
	}
	if existing, err := service.repository.FindROMFileBySHA256(ctx, hash.SHA256); err != nil {
		return err
	} else if existing != nil {
		return fmt.Errorf("discs: the library already holds this CHD as %s", existing.ID)
	}
	key, err := service.storage.Adopt(ctx, output, hash.SHA256)
	if err != nil {
		return err
	}
	// Once adopted the CHD is kept: a cancel arriving now is too late, and is ignored.
	return service.repository.ReplaceROMFileContent(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, romdomain.FormatCHD)
}

// refuseHeldISO reports a duplicate when a file other than romFileID holds the ISO image of
// size bytes with hash compressed, as a CD or a DVD CHD.
func (service *Service) refuseHeldISO(ctx context.Context, romFileID string, size int64, hash romdomain.ROMHash) error {
	for _, identity := range romdomain.ISOIdentities(size, hash) {
		if existing, err := service.repository.FindROMFileByDiscIdentity(ctx, identity); err != nil {
			return err
		} else if existing != nil && existing.ID != romFileID {
			return fault.ROMAlreadyExists(existing.ID, identity)
		}
	}
	return nil
}

// compressISO turns an ISO image into a CD or DVD CHD, as ISOMedia decides. The CHD records the
// ISO as its one track: the ISO's hashes keep identifying the disc, and the ISO downloads again
// exactly as uploaded.
func (service *Service) compressISO(ctx context.Context, romFile romdomain.ROMFile) error {
	media, ok := service.ISOMedia(ctx, romFile)
	if !ok {
		return ErrNotCompressible
	}
	size := int64(romFile.Size)
	if err := service.refuseHeldISO(ctx, romFile.ID, size, romFile.Hash); err != nil {
		return err
	}
	source, err := service.storage.LocalPath(romFile.StoragePath)
	if err != nil {
		return err
	}
	service.setCompressionProgress(romFile.ID, 0)
	defer service.setCompressionProgress("", 0)
	work, err := service.storage.WorkDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	output := filepath.Join(work, "disc.chd")
	report := func(done, total uint64) {
		service.setCompressionProgress(romFile.ID, compressedPercent(done, total))
	}
	format, want := romdomain.FormatDVD, romdomain.ISOTrack(size, romFile.Hash)
	if media == romdomain.MediaCD {
		format, want = romdomain.FormatCHD, romdomain.ISOCDTrack(size, romFile.Hash)
		err = service.compressISOAsCD(ctx, source, work, output, report)
	} else {
		compressor, _ := service.dvdCompressor()
		err = compressor.CompressDVD(ctx, source, output, report)
	}
	if err != nil {
		return err
	}
	service.setCompressionProgress(romFile.ID, 100)

	chd, err := os.Open(output)
	if err != nil {
		return err
	}
	defer chd.Close()
	info, err := chd.Stat()
	if err != nil {
		return err
	}
	var tracks []romdomain.DiscTrack
	if format == romdomain.FormatDVD {
		track, readable, readErr := service.images.InspectDVD(ctx, chd, info.Size())
		tracks, ok, err = []romdomain.DiscTrack{track}, readable, readErr
	} else {
		tracks, ok, err = service.images.Inspect(ctx, chd, info.Size(), "disc")
	}
	if err != nil || !ok {
		return fmt.Errorf("discs: the compressed CHD cannot be read back: %v", err)
	}
	if len(tracks) != 1 || tracks[0].Mode != want.Mode || tracks[0].Size != want.Size || !tracks[0].Hash.MatchesContent(want.Hash) {
		return fmt.Errorf("discs: the compressed CHD does not reproduce the ISO exactly; keeping it")
	}
	digest := service.hasher.NewDigest()
	if _, err := io.Copy(digest, io.NewSectionReader(chd, 0, info.Size())); err != nil {
		return err
	}
	hash, err := digest.Sum()
	if err != nil {
		return fault.Internal(err)
	}
	if existing, err := service.repository.FindROMFileBySHA256(ctx, hash.SHA256); err != nil {
		return err
	} else if existing != nil {
		return fmt.Errorf("discs: the library already holds this CHD as %s", existing.ID)
	}
	key, err := service.storage.Adopt(ctx, output, hash.SHA256)
	if err != nil {
		return err
	}
	// Once adopted the CHD is kept: a cancel arriving now is too late, and is ignored.
	return service.repository.ReplaceROMFileDisc(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, format, romdomain.DiscIdentity(tracks), tracks)
}

// compressISOAsCD makes a CD CHD at output from the ISO image at source, as one MODE1/2048
// track: the sheet chdman would be given for it, written in work beside the ISO.
func (service *Service) compressISOAsCD(ctx context.Context, source, work, output string, progress func(done, total uint64)) error {
	image := filepath.Join(work, "disc.iso")
	// A hard link costs nothing; the compressor only reads the image.
	if err := os.Link(source, image); err != nil {
		if err := copyFile(source, image); err != nil {
			return err
		}
	}
	sheet := filepath.Join(work, "disc.cue")
	if err := os.WriteFile(sheet, []byte("FILE \"disc.iso\" BINARY\n  TRACK 01 MODE1/2048\n    INDEX 01 00:00:00\n"), 0o600); err != nil {
		return err
	}
	return service.compressor.Compress(ctx, sheet, output, progress)
}

// CompressPending compresses the discs asked to be compressed, one at a time, until none
// remain or ctx ends, and returns how many it compressed. A disc that fails keeps why, and its
// request is dropped, so the disc stays as it was and can be asked again. A disc cancelled by
// an administrator only loses its request.
func (service *Service) CompressPending(ctx context.Context) (int, error) {
	if service.compressor == nil {
		return 0, nil
	}
	compressed := 0
	for ctx.Err() == nil {
		files, err := service.repository.ListCompressionRequests(ctx, 1)
		if err != nil || len(files) == 0 {
			return compressed, err
		}
		id := files[0].ID
		discCtx, cancel := context.WithCancel(ctx)
		job := service.startCompression(id, cancel)
		err = service.Compress(discCtx, id)
		cancel()
		service.setCompressionProgress("", 0)
		switch {
		case err == nil:
			compressed++
			service.recordCompression(ctx, files[0], nil)
			service.discChanged(ctx, id)
		case ctx.Err() != nil:
			// The server is stopping: the request stays, to resume after the restart.
			return compressed, ctx.Err()
		case service.wasCancelled(job):
			slog.InfoContext(ctx, "disc compression cancelled", "rom_file_id", id)
			if err := service.repository.SetCompressRequested(ctx, id, false); err != nil {
				return compressed, err
			}
		default:
			slog.WarnContext(ctx, "could not compress disc to CHD", "rom_file_id", id, "error", err)
			if err := service.repository.SetCompressionFailed(ctx, id, failureReason(err), time.Now()); err != nil {
				return compressed, err
			}
			service.recordCompression(ctx, files[0], err)
		}
	}
	return compressed, ctx.Err()
}

// maxFailureReason bounds the reason kept for a failed compression, in bytes.
const maxFailureReason = 1000

// failureReason is err's message, cut to maxFailureReason bytes without splitting a character.
func failureReason(err error) string {
	return truncateReason(err.Error(), maxFailureReason)
}

// truncateReason cuts reason to limit bytes without splitting a character.
func truncateReason(reason string, limit int) string {
	if len(reason) <= limit {
		return reason
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(reason[cut]) {
		cut--
	}
	return reason[:cut]
}

// RequestCompressionByID asks for the file romFileID to be compressed, as RequestCompression.
func (service *Service) RequestCompressionByID(ctx context.Context, romFileID string) error {
	file, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil {
		return err
	}
	if file == nil {
		return fault.NotFound()
	}
	if service.compressor == nil {
		return ErrNoCompressor
	}
	if !service.CanCompressFile(ctx, *file) {
		return fault.NotCompressible("this file can no longer be compressed")
	}
	return service.repository.SetCompressRequested(ctx, romFileID, true)
}

// ErrNoCompressor reports that compression was asked for on a service without a compressor.
var ErrNoCompressor = fault.Validation("this server cannot compress discs")

// RequestCompression asks for a disc kept as tracks, or an ISO image, to be compressed to CHD in
// the background.
func (service *Service) RequestCompression(ctx context.Context, romFile romdomain.ROMFile) error {
	if service.compressor == nil {
		return ErrNoCompressor
	}
	if !service.CanCompressFile(ctx, romFile) {
		return fault.Validation("only discs kept as CUE/BIN tracks and ISO images can be compressed")
	}
	return service.repository.SetCompressRequested(ctx, romFile.ID, true)
}

// sheetPath is where a disc's uploaded sheet is kept.
func sheetPath(romFile romdomain.ROMFile) string {
	if romFile.SheetPath != nil {
		return *romFile.SheetPath
	}
	return romFile.StoragePath
}

// sheetKindOf tells a CUE sheet from a GDI file by its content.
func sheetKindOf(sheet []byte) SheetKind {
	if _, err := ParseSheet(SheetCUE, string(sheet)); err == nil {
		return SheetCUE
	}
	return SheetGDI
}

// compressibleSheet reports a CUE sheet of an ordinary CD. A GD-ROM is either a GDI file or a CUE
// sheet with REM lines naming both of its density areas, as Redump writes for Dreamcast discs;
// the sheet rewritten for compressing would lose those lines, and the CHD with them that layout.
func compressibleSheet(sheet []byte) bool {
	if sheetKindOf(sheet) != SheetCUE {
		return false
	}
	var single, high bool
	for line := range strings.Lines(strings.ToUpper(string(sheet))) {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "REM" && fields[2] == "AREA" {
			single = single || fields[1] == "SINGLE-DENSITY"
			high = high || fields[1] == "HIGH-DENSITY"
		}
	}
	return !(single && high)
}

// IndexPending inspects files stored before discs were recognized, a batch at a time.
func (service *Service) IndexPending(ctx context.Context) (int, error) {
	indexed := 0
	for ctx.Err() == nil {
		files, err := service.repository.ListROMFilesByFormat(ctx, romdomain.FormatPending, 20)
		if err != nil || len(files) == 0 {
			return indexed, err
		}
		for _, file := range files {
			err := service.Index(ctx, file, "disc")
			if fault.IsCode(err, fault.CodeROMAlreadyExists) {
				// Two files already held the same disc; keep both, indexed but without identity.
				format, tracks := service.inspectQuietly(ctx, file)
				err = service.repository.SaveDisc(ctx, file.ID, format, nil, tracks)
			}
			if err != nil {
				return indexed, err
			}
			service.discChanged(ctx, file.ID)
			indexed++
		}
	}
	return indexed, ctx.Err()
}

// inspectQuietly returns the format and tracks a stored file has, as Index finds them.
func (service *Service) inspectQuietly(ctx context.Context, file romdomain.ROMFile) (romdomain.FileFormat, []romdomain.DiscTrack) {
	content, err := service.storage.Open(ctx, file.StoragePath)
	if err != nil {
		return romdomain.FormatFile, nil
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return romdomain.FormatFile, nil
	}
	if tracks, ok, err := service.images.Inspect(ctx, random, content.Size, "disc"); ok && err == nil {
		return romdomain.FormatCHD, tracks
	}
	if track, ok, err := service.images.InspectDVD(ctx, random, content.Size); ok && err == nil {
		return romdomain.FormatDVD, []romdomain.DiscTrack{track}
	}
	return romdomain.FormatFile, nil
}

// zipWriter writes the entries of a download zip: Deflate at the default level, stored for
// formats that are compressed already, every entry stamped with one modification time.
type zipWriter struct {
	archive  *zip.Writer
	modified time.Time
}

func newZipWriter(out io.Writer) *zipWriter {
	archive := zip.NewWriter(out)
	archive.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(w, flate.DefaultCompression)
	})
	return &zipWriter{archive: archive, modified: time.Now()}
}

// zipMethod stores the disc formats that are compressed already, and deflates the rest.
func zipMethod(name string) uint16 {
	switch strings.ToLower(path.Ext(name)) {
	case ".chd", ".cso", ".rvz", ".pbp":
		return zip.Store
	}
	return zip.Deflate
}

// safeEntryName reports whether name is a relative zip path with forward slashes and no empty,
// "." or ".." segment, so extracting it cannot leave the folder it is extracted into.
func safeEntryName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	for segment := range strings.SplitSeq(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func (writer *zipWriter) add(name string, size int64, write func(io.Writer) error) error {
	if !safeEntryName(name) {
		return fault.Validation(fmt.Sprintf("cannot put %q in a zip", name))
	}
	header := &zip.FileHeader{Name: name, Method: zipMethod(name), Modified: writer.modified}
	header.SetMode(0o644)
	if size >= 0 {
		header.UncompressedSize64 = uint64(size)
	}
	entry, err := writer.archive.CreateHeader(header)
	if err != nil {
		return err
	}
	return write(entry)
}

func (writer *zipWriter) close() error { return writer.archive.Close() }

// Archive writes a disc as a zip of its sheet and track files, named after base. A disc
// uploaded as a sheet and tracks comes back exactly as uploaded (its sheet, its file names,
// tracks that shared a file joined again), rebuilt from its CHD if it was compressed since; a
// disc uploaded as a CHD gets the sheet and files chdman extractcd would write.
func (service *Service) Archive(ctx context.Context, romFile romdomain.ROMFile, base string, out io.Writer) error {
	if romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatTracks {
		return fault.Validation("this ROM is not a disc")
	}
	archive := newZipWriter(out)
	if err := service.writeDisc(ctx, romFile, base, archive.add); err != nil {
		return err
	}
	return archive.close()
}

// ArchiveDiscs writes every disc of a title in one zip, with a playlist, title.m3u, as its last
// entry. A disc kept as tracks goes in a folder named after it, since track names can repeat
// between discs; any other disc is one file, copied from storage as it is.
func (service *Service) ArchiveDiscs(ctx context.Context, title string, discs []romdomain.ArchiveDisc, out io.Writer) error {
	archive := newZipWriter(out)
	if err := service.writeDiscs(ctx, archive, "", title, discs); err != nil {
		return err
	}
	return archive.close()
}

// ArchiveTitles writes many titles in one zip, as they come, each in its folder: a title of one
// disc as one file (or, kept as tracks, a folder of them), a title of several discs as a folder
// of its discs and a playlist. A name already used in a folder, ignoring case, gets " (2)",
// " (3)" and so on. note, when it returns text, adds a file at the archive's root last.
func (service *Service) ArchiveTitles(ctx context.Context, titles iter.Seq2[romdomain.ArchiveTitle, error], note func() (name, text string), out io.Writer) error {
	archive := newZipWriter(out)
	used := map[string]bool{}
	for title, err := range titles {
		if err != nil {
			return err
		}
		folder := entrySegment(title.Folder, "Other")
		name := uniqueEntryName(used, folder, entrySegment(title.Name, "ROM"))
		switch len(title.Discs) {
		case 0:
			continue
		case 1:
			disc := title.Discs[0]
			disc.Name = name
			if _, err := service.writeArchiveDisc(ctx, archive, folder+"/", disc); err != nil {
				return err
			}
		default:
			if err := service.writeDiscs(ctx, archive, folder+"/"+name+"/", name, title.Discs); err != nil {
				return err
			}
		}
	}
	if note != nil {
		if name, text := note(); text != "" {
			if err := archive.add(name, int64(len(text)), func(w io.Writer) error {
				_, err := io.WriteString(w, text)
				return err
			}); err != nil {
				return err
			}
		}
	}
	return archive.close()
}

// entrySegment makes name usable as one segment of a zip path, or returns fallback.
func entrySegment(name, fallback string) string {
	name = strings.TrimSpace(strings.NewReplacer("/", " ", "\\", " ").Replace(name))
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	return name
}

// uniqueEntryName returns name, numbered if folder already has it, and marks it used.
func uniqueEntryName(used map[string]bool, folder, name string) string {
	candidate := name
	for number := 2; used[strings.ToLower(folder+"/"+candidate)]; number++ {
		candidate = fmt.Sprintf("%s (%d)", name, number)
	}
	used[strings.ToLower(folder+"/"+candidate)] = true
	return candidate
}

// writeDiscs adds a title's discs under prefix, then a playlist of them, title.m3u, beside them.
func (service *Service) writeDiscs(ctx context.Context, archive *zipWriter, prefix, title string, discs []romdomain.ArchiveDisc) error {
	var playlist strings.Builder
	for _, disc := range discs {
		line, err := service.writeArchiveDisc(ctx, archive, prefix, disc)
		if err != nil {
			return err
		}
		playlist.WriteString(line)
		playlist.WriteByte('\n')
	}
	text := playlist.String()
	return archive.add(prefix+title+".m3u", int64(len(text)), func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

// writeArchiveDisc adds one disc under prefix and returns the path, relative to prefix, a playlist
// names it by: a disc kept as tracks is a folder named after it, and its sheet is that path.
func (service *Service) writeArchiveDisc(ctx context.Context, archive *zipWriter, prefix string, disc romdomain.ArchiveDisc) (string, error) {
	if !disc.AsTracks {
		extension := path.Ext(disc.Filename)
		if disc.ROMFile.Format == romdomain.FormatCHD || disc.ROMFile.Format == romdomain.FormatDVD {
			extension = ".chd" // stored as a CHD, though perhaps uploaded as an ISO
		}
		line := disc.Name + extension
		return line, service.copyStored(ctx, disc.ROMFile, prefix+line, archive.add)
	}
	var line string
	add := func(name string, size int64, write func(io.Writer) error) error {
		entry := disc.Name + "/" + name
		if ext := strings.ToLower(path.Ext(name)); line == "" && (ext == ".cue" || ext == ".gdi") {
			line = entry
		}
		return archive.add(prefix+entry, size, write)
	}
	if err := service.writeDisc(ctx, disc.ROMFile, disc.Name, add); err != nil {
		return "", err
	}
	if line == "" {
		return "", fault.Internal(fmt.Errorf("disc %q has no sheet", disc.Name))
	}
	return line, nil
}

// copyStored adds a disc's stored file as one entry.
func (service *Service) copyStored(ctx context.Context, romFile romdomain.ROMFile, name string, add AddFile) error {
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	return add(name, content.Size, func(w io.Writer) error {
		_, err := io.Copy(w, content)
		return err
	})
}

// writeDisc adds a disc's sheet and track files, named after base, through add.
func (service *Service) writeDisc(ctx context.Context, romFile romdomain.ROMFile, base string, add AddFile) error {
	if romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatTracks {
		return fault.Validation("this ROM is not a disc")
	}
	var chd io.ReaderAt
	var chdSize int64
	if romFile.Format == romdomain.FormatCHD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		if chd, err = readerAt(content); err != nil {
			return err
		}
		chdSize = content.Size
		if romFile.SheetPath == nil {
			return service.images.Extract(ctx, chd, chdSize, base, add)
		}
	}

	sheet, err := service.storage.Read(ctx, sheetPath(romFile))
	if err != nil {
		return err
	}
	extension := ".cue"
	if sheetKindOf(sheet) == SheetGDI {
		extension = ".gdi"
	}
	if err := add(base+extension, int64(len(sheet)), func(writer io.Writer) error {
		_, err := writer.Write(sheet)
		return err
	}); err != nil {
		return err
	}
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return err
	}
	// Tracks are in order, so tracks that shared an uploaded file are consecutive.
	for start := 0; start < len(tracks); {
		end, size := start, int64(0)
		for end < len(tracks) && tracks[end].Filename == tracks[start].Filename {
			size += tracks[end].Size
			end++
		}
		group := tracks[start:end]
		if err := add(group[0].Filename, size, func(writer io.Writer) error {
			for _, track := range group {
				if err := service.writeTrack(ctx, chd, chdSize, track, writer); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		start = end
	}
	return nil
}

// writeTrack writes a track's file: rebuilt from the CHD when there is one, else as stored.
func (service *Service) writeTrack(ctx context.Context, chd io.ReaderAt, chdSize int64, track romdomain.DiscTrack, out io.Writer) error {
	if chd != nil {
		return service.images.WriteTrack(ctx, chd, chdSize, track.Number, out)
	}
	if track.StoragePath == nil {
		return fault.Internal(fmt.Errorf("track %d has no stored file", track.Number))
	}
	content, err := service.storage.Open(ctx, *track.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	_, err = io.Copy(out, content)
	return err
}

// ISO writes a single-track MODE1 disc as an ISO image: the 2048 data bytes of each sector. A
// DVD CHD writes the ISO it holds.
func (service *Service) ISO(ctx context.Context, romFile romdomain.ROMFile, out io.Writer) error {
	if romFile.Format == romdomain.FormatDVD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		random, err := readerAt(content)
		if err != nil {
			return err
		}
		return service.images.WriteDVD(ctx, random, content.Size, out)
	}
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return err
	}
	if !romdomain.ISOAvailable(tracks) {
		return fault.Validation("only a disc with a single MODE1 data track can download as an ISO")
	}
	var chd io.ReaderAt
	var chdSize int64
	if romFile.Format == romdomain.FormatCHD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		if chd, err = readerAt(content); err != nil {
			return err
		}
		chdSize = content.Size
	}
	writer := out
	if tracks[0].SectorBytes == 2352 {
		writer = &isoWriter{out: out}
	}
	return service.writeTrack(ctx, chd, chdSize, tracks[0], writer)
}

// isoWriter keeps the 2048 user-data bytes of each raw 2352-byte MODE1 sector.
type isoWriter struct {
	out    io.Writer
	sector [2352]byte
	filled int
}

func (writer *isoWriter) Write(data []byte) (int, error) {
	written := len(data)
	for len(data) > 0 {
		copied := copy(writer.sector[writer.filled:], data)
		writer.filled += copied
		data = data[copied:]
		if writer.filled == len(writer.sector) {
			if _, err := writer.out.Write(writer.sector[16:2064]); err != nil {
				return 0, err
			}
			writer.filled = 0
		}
	}
	return written, nil
}

func copyFile(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	return errors.Join(copyErr, out.Close())
}

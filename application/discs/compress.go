package discs

import (
	"context"
	"errors"
	"fmt"
	"github.com/lcmps/retroxide/application/live"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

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
	changed := ""
	switch {
	case romFileID == "":
		if service.running != nil {
			changed = service.running.romFileID
		}
		service.running = nil
	case service.running == nil || service.running.romFileID != romFileID:
		service.running = &compression{romFileID: romFileID, percent: percent}
		changed = romFileID
	case service.running.percent != percent:
		service.running.percent = percent
		changed = romFileID
	}
	service.progressLock.Unlock()
	service.announce(changed)
}

// startCompression registers the disc CompressPending is about to compress, so it can be
// cancelled from the moment it is picked.
func (service *Service) startCompression(romFileID string, cancel context.CancelFunc) *compression {
	service.progressLock.Lock()
	running := &compression{romFileID: romFileID, cancel: cancel}
	service.running = running
	service.progressLock.Unlock()
	service.announce(romFileID)
	return running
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

// ErrNotCompressible reports a file that is neither a disc kept as tracks, an ISO image, nor a CHD
// that can be compressed further.
var ErrNotCompressible = errors.New("discs: not a disc kept as separate tracks, an ISO image, or a CHD made with weaker settings")

// Compress turns a disc kept as tracks into a CD CHD, or an ISO image into a DVD CHD, and
// compresses a CHD made with weaker settings again (see recompress). The CHD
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
	if romFile != nil && (romFile.Format == romdomain.FormatCHD || romFile.Format == romdomain.FormatDVD) {
		return service.recompress(ctx, *romFile)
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
	hash, key, err := service.adoptCHD(ctx, output, chd, info.Size())
	if err != nil {
		return err
	}
	// Once adopted the CHD is kept: a cancel arriving now is too late, and is ignored.
	if err := service.repository.ReplaceROMFileContent(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, romdomain.FormatCHD); err != nil {
		return err
	}
	replaced := []string{romFile.StoragePath}
	for _, track := range tracks {
		replaced = append(replaced, *track.StoragePath)
	}
	service.release(ctx, replaced...)
	return nil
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
	hash, key, err := service.adoptCHD(ctx, output, chd, info.Size())
	if err != nil {
		return err
	}
	// Once adopted the CHD is kept: a cancel arriving now is too late, and is ignored.
	if err := service.repository.ReplaceROMFileDisc(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, format, romdomain.DiscIdentity(tracks), tracks); err != nil {
		return err
	}
	service.release(ctx, romFile.StoragePath)
	return nil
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
		// The outcome is saved: the disc's page, and the library, can show it.
		service.announce(id, live.TopicROMs)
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
	if !service.CanCompressFile(ctx, *file) && !service.CanRecompressFile(ctx, *file) {
		return fault.NotCompressible("this file can no longer be compressed")
	}
	return service.repository.SetCompressRequested(ctx, romFileID, true)
}

// ErrNoCompressor reports that compression was asked for on a service without a compressor.
var ErrNoCompressor = fault.Validation("this server cannot compress discs")

// RequestCompression asks for a disc kept as tracks, or an ISO image, to be compressed to CHD in
// the background, or for a CHD made with weaker settings to be compressed again.
func (service *Service) RequestCompression(ctx context.Context, romFile romdomain.ROMFile) error {
	if service.compressor == nil {
		return ErrNoCompressor
	}
	if !service.CanCompressFile(ctx, romFile) && !service.CanRecompressFile(ctx, romFile) {
		return fault.Validation("only discs kept as CUE/BIN tracks, ISO images, and CHDs made with weaker settings can be compressed")
	}
	return service.repository.SetCompressRequested(ctx, romFile.ID, true)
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

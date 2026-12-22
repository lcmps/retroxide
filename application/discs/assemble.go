package discs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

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
	// One read tells how the CHD compares with its own hashes, and gives its tracks.
	scan, err := service.images.Scan(ctx, random, content.Size, base)
	if err != nil {
		return err
	}
	if err := service.recordCHDCheck(ctx, romFile, scan.Check); err != nil {
		return err
	}
	if scan.ReadErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A damaged or unsupported CHD stays a plain file: it can still be downloaded.
		slog.WarnContext(ctx, "could not read disc image", "rom_file_id", romFile.ID, "error", scan.ReadErr)
	}
	format, tracks := scan.Format, scan.Tracks
	if format == "" {
		if content.Size > 0 && content.Size%romdomain.ISOSectorBytes == 0 {
			// An ISO whose CHD the library holds is that disc again.
			if err := service.refuseHeldISO(ctx, romFile.ID, content.Size, romFile.Hash); err != nil {
				return err
			}
		}
		return service.repository.SaveDisc(ctx, romFile.ID, romdomain.FormatFile, nil, nil)
	}
	identity := romdomain.DiscIdentity(tracks)
	existing, err := service.repository.FindROMFileByDiscIdentity(ctx, identity)
	if err == nil && existing == nil && len(tracks) == 1 {
		existing, err = service.heldISO(ctx, tracks[0])
	}
	if err != nil {
		return err
	}
	if existing != nil && existing.ID != romFile.ID {
		if taken, err := service.takeOver(ctx, romFile, scan, *existing); err != nil || taken {
			return errors.Join(fault.ROMAlreadyExists(existing.ID, identity), err, ifTaken(taken))
		}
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

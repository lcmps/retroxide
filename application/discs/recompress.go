package discs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// Recompressor is a Compressor that also compresses a CHD again, as chdman copy does.
type Recompressor interface {
	// Recompress writes the CD or DVD CHD at source again at output with the codecs Compress
	// uses, telling progress how many bytes of the disc are done. The content stays the same, a
	// CD's subcode included; a source that does not match its own stored hash is an error.
	Recompress(ctx context.Context, source, output string, progress func(done, total uint64)) error
}

// errNotSmaller reports a CHD that gains nothing from being compressed again.
var errNotSmaller = errors.New("compressing this CHD again does not make it smaller; it is kept as it was")

// CanRecompressFile reports whether a CHD was made with faster but weaker settings than this
// server compresses with, so compressing it again should make it smaller. It is never done
// unasked: such a CHD may have been chosen because it is lighter to read while playing. A file
// that cannot be read means no.
func (service *Service) CanRecompressFile(ctx context.Context, romFile romdomain.ROMFile) bool {
	if _, ok := service.compressor.(Recompressor); !ok || romFile.DiscIdentity == nil ||
		romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatDVD {
		return false
	}
	if known, ok := service.recompressible.Load(romFile.StoragePath); ok {
		return known.(bool)
	}
	weak, err := service.weaklyCompressed(ctx, romFile.StoragePath)
	if err != nil {
		// Not remembered: the next view tries the disk again.
		slog.WarnContext(ctx, "could not read a CHD's settings", "rom_file_id", romFile.ID, "error", err)
		return false
	}
	service.recompressible.Store(romFile.StoragePath, weak)
	return weak
}

func (service *Service) weaklyCompressed(ctx context.Context, storagePath string) (bool, error) {
	content, err := service.storage.Open(ctx, storagePath)
	if err != nil {
		return false, err
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return false, err
	}
	return service.images.WeaklyCompressed(random, content.Size)
}

// recompress compresses a CHD again. The new one replaces it only when it is smaller and reading
// it back gives every track's exact hashes.
func (service *Service) recompress(ctx context.Context, romFile romdomain.ROMFile) error {
	compressor, ok := service.compressor.(Recompressor)
	if !ok || !service.CanRecompressFile(ctx, romFile) {
		return ErrNotCompressible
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
	if err := compressor.Recompress(ctx, source, output, func(done, total uint64) {
		service.setCompressionProgress(romFile.ID, compressedPercent(done, total))
	}); err != nil {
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
	if uint64(info.Size()) >= romFile.Size {
		service.recompressible.Store(romFile.StoragePath, false)
		return errNotSmaller
	}
	var tracks []romdomain.DiscTrack
	if romFile.Format == romdomain.FormatDVD {
		track, readable, readErr := service.images.InspectDVD(ctx, chd, info.Size())
		tracks, ok, err = []romdomain.DiscTrack{track}, readable, readErr
	} else {
		tracks, ok, err = service.images.Inspect(ctx, chd, info.Size(), "disc")
	}
	if err != nil || !ok {
		return fmt.Errorf("discs: the compressed CHD cannot be read back: %v", err)
	}
	if romdomain.DiscIdentity(tracks) != *romFile.DiscIdentity {
		return errors.New("discs: the compressed CHD does not reproduce the disc exactly; keeping the stored one")
	}
	hash, key, err := service.adoptCHD(ctx, output, chd, info.Size())
	if err != nil {
		return err
	}
	// Once adopted the CHD is kept: a cancel arriving now is too late, and is ignored.
	if err := service.repository.ReplaceROMFileContent(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, romFile.Format); err != nil {
		return err
	}
	service.release(ctx, romFile.StoragePath)
	return nil
}

// adoptCHD moves the CHD made at output, open as chd and size bytes long, into storage, and
// returns its hashes and storage path. One the library already holds is refused.
func (service *Service) adoptCHD(ctx context.Context, output string, chd io.ReaderAt, size int64) (romdomain.ROMHash, string, error) {
	digest := service.hasher.NewDigest()
	if _, err := io.Copy(digest, io.NewSectionReader(chd, 0, size)); err != nil {
		return romdomain.ROMHash{}, "", err
	}
	hash, err := digest.Sum()
	if err != nil {
		return romdomain.ROMHash{}, "", fault.Internal(err)
	}
	if existing, err := service.repository.FindROMFileBySHA256(ctx, hash.SHA256); err != nil {
		return romdomain.ROMHash{}, "", err
	} else if existing != nil {
		return romdomain.ROMHash{}, "", fmt.Errorf("discs: the library already holds this CHD as %s", existing.ID)
	}
	key, err := service.storage.Adopt(ctx, output, hash.SHA256)
	return hash, key, err
}

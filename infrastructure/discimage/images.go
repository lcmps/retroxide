// Package discimage adapts the CHD reader and the chdman-go library to the disc service.
package discimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/chd"
)

// Hasher computes the hash bundle that identifies content.
type Hasher interface {
	NewDigest() romdomain.Digest
}

// Images reads CHD images.
type Images struct {
	hasher Hasher
}

func NewImages(hasher Hasher) Images {
	return Images{hasher: hasher}
}

var _ discs.Images = Images{}

func (images Images) Inspect(ctx context.Context, content io.ReaderAt, size int64, base string) ([]romdomain.DiscTrack, bool, error) {
	reader, disc, ok, err := openDisc(content, size)
	if !ok || err != nil {
		return nil, ok, err
	}
	tracks := make([]romdomain.DiscTrack, len(disc.Tracks))
	for index, track := range disc.Tracks {
		if err := ctx.Err(); err != nil {
			return nil, true, err
		}
		digest := images.hasher.NewDigest()
		written, err := reader.ExtractTrack(ctx, track, backgroundWorkers(), digest)
		if err != nil {
			return nil, true, err
		}
		hash, err := digest.Sum()
		if err != nil {
			return nil, true, err
		}
		tracks[index] = romdomain.DiscTrack{
			Number: track.Number, Mode: track.CueMode(), SectorBytes: track.SectorBytes,
			Frames: track.FileFrames(), Pregap: track.Pregap, PregapStored: track.PregapStored,
			Postgap: track.Postgap, Size: written, Hash: hash, Filename: disc.TrackFileName(base, track),
		}
	}
	return tracks, true, nil
}

func (images Images) Extract(ctx context.Context, content io.ReaderAt, size int64, base string, add discs.AddFile) error {
	reader, disc, ok, err := openDisc(content, size)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("discimage: not a CD or GD-ROM image")
	}
	sheet := disc.Sheet(base)
	if err := add(disc.SheetName(base), int64(len(sheet)), func(writer io.Writer) error {
		_, err := io.Copy(writer, bytes.NewReader([]byte(sheet)))
		return err
	}); err != nil {
		return err
	}
	for _, track := range disc.Tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := add(disc.TrackFileName(base, track), track.FileBytes(), func(writer io.Writer) error {
			_, err := reader.ExtractTrack(ctx, track, downloadWorkers(), writer)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (images Images) WriteTrack(ctx context.Context, content io.ReaderAt, size int64, number int, out io.Writer) error {
	reader, disc, ok, err := openDisc(content, size)
	if err != nil {
		return err
	}
	if !ok || number < 1 || number > len(disc.Tracks) {
		return errors.New("discimage: no such track")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = reader.ExtractTrack(ctx, disc.Tracks[number-1], downloadWorkers(), out)
	return err
}

// InspectDVD hashes the ISO image a DVD CHD holds and returns it as the disc's one track.
func (images Images) InspectDVD(ctx context.Context, content io.ReaderAt, size int64) (romdomain.DiscTrack, bool, error) {
	reader, ok, err := openDVD(content, size)
	if !ok || err != nil {
		return romdomain.DiscTrack{}, ok, err
	}
	digest := images.hasher.NewDigest()
	written, err := copyDVD(ctx, reader, backgroundWorkers(), digest)
	if err != nil {
		return romdomain.DiscTrack{}, true, err
	}
	hash, err := digest.Sum()
	if err != nil {
		return romdomain.DiscTrack{}, true, err
	}
	return romdomain.ISOTrack(written, hash), true, nil
}

// WriteDVD writes the ISO image a DVD CHD holds.
func (images Images) WriteDVD(ctx context.Context, content io.ReaderAt, size int64, out io.Writer) error {
	reader, ok, err := openDVD(content, size)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("discimage: not a DVD image")
	}
	_, err = copyDVD(ctx, reader, downloadWorkers(), out)
	return err
}

// Sectors reads single sectors of a CD or DVD CHD.
func (images Images) Sectors(content io.ReaderAt, size int64) (discs.SectorReader, bool, error) {
	reader, err := chd.Open(content, size)
	switch {
	case errors.Is(err, chd.ErrNotCHD), errors.Is(err, chd.ErrUnsupported), errors.Is(err, chd.ErrCorrupt):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	if disc := reader.Info().Disc; disc != chdman.DiscCD && disc != chdman.DiscDVD {
		return nil, false, nil
	}
	return userData{reader}, true, nil
}

// WeaklyCompressed reports a CD or DVD CHD made without LZMA: uncompressed, or with the faster
// codecs some tools prefer, zstd or deflate.
func (images Images) WeaklyCompressed(content io.ReaderAt, size int64) (bool, error) {
	reader, err := chd.Open(content, size)
	if errors.Is(err, chd.ErrNotCHD) || errors.Is(err, chd.ErrUnsupported) || errors.Is(err, chd.ErrCorrupt) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info := reader.Info()
	if info.Disc != chdman.DiscCD && info.Disc != chdman.DiscDVD {
		return false, nil
	}
	return !slices.Contains(info.Codecs, "lzma") && !slices.Contains(info.Codecs, "cdlz"), nil
}

// Check compares a CHD's content with the hashes stored in it. A panic in the library, which a
// damaged file might cause, is returned as an error.
func (images Images) Check(ctx context.Context, content io.ReaderAt, size int64) (check romdomain.CHDCheck, err error) {
	defer func() {
		if value := recover(); value != nil {
			check, err = "", fmt.Errorf("checking a chd panicked: %v", value)
		}
	}()
	reader, err := chd.Open(content, size)
	status := chdman.VerifyNotVerifiable
	if err == nil {
		status, err = reader.Verify(ctx, backgroundWorkers())
	}
	switch {
	case errors.Is(err, chd.ErrNotCHD):
		return "", nil
	case errors.Is(err, chd.ErrUnsupported):
		return romdomain.CHDCheckUnavailable, nil
	case errors.Is(err, chd.ErrCorrupt):
		return romdomain.CHDCheckDamaged, nil
	case err != nil:
		return "", err
	case status == chdman.VerifyOK:
		return romdomain.CHDCheckOK, nil
	case status == chdman.VerifyMismatch:
		return romdomain.CHDCheckMismatch, nil
	}
	return romdomain.CHDCheckUnavailable, nil
}

// userData gives sectors without user data, such as audio, and damaged ones no content instead
// of an error: whoever looks for a file there finds none.
type userData struct{ reader *chd.Reader }

func (sectors userData) ReadUserData(lba uint32, sector []byte) error {
	err := sectors.reader.ReadUserData(lba, sector)
	if errors.Is(err, chdman.ErrNoUserData) || errors.Is(err, chd.ErrCorrupt) {
		clear(sector)
		return nil
	}
	return err
}

// copyDVD writes the ISO image a DVD CHD holds to out, decompressing on workers goroutines.
func copyDVD(ctx context.Context, reader *chd.Reader, workers int, out io.Writer) (int64, error) {
	info := reader.Info()
	return chd.Copy(ctx, out, reader, 0, int64(info.LogicalBytes), int(info.HunkBytes), workers, nil)
}

// maxDownloadWorkers bounds the goroutines decompressing one download, so several at once share
// the server's cores.
const maxDownloadWorkers = 4

func downloadWorkers() int { return min(runtime.GOMAXPROCS(0), maxDownloadWorkers) }

// openDVD opens content as a DVD CHD; ok is false for anything else.
func openDVD(content io.ReaderAt, size int64) (*chd.Reader, bool, error) {
	reader, err := chd.Open(content, size)
	switch {
	case errors.Is(err, chd.ErrNotCHD), errors.Is(err, chd.ErrUnsupported), errors.Is(err, chd.ErrCorrupt):
		// Not this reader's to judge: a CHD it cannot open is not taken for a DVD.
		return nil, false, nil
	case err != nil:
		return nil, false, err
	case reader.Info().Disc != chdman.DiscDVD:
		return nil, false, nil
	case reader.Info().LogicalBytes%romdomain.ISOSectorBytes != 0:
		return nil, true, fmt.Errorf("discimage: a DVD CHD of %d bytes is not whole sectors", reader.Info().LogicalBytes)
	}
	return reader, true, nil
}

// openDisc opens content as a CD or GD-ROM CHD; ok is false for anything else.
func openDisc(content io.ReaderAt, size int64) (*chd.Reader, *chd.Disc, bool, error) {
	reader, err := chd.Open(content, size)
	if errors.Is(err, chd.ErrNotCHD) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, true, err
	}
	if !reader.IsCD() {
		return nil, nil, false, nil
	}
	disc, err := reader.Disc()
	if err != nil {
		return nil, nil, true, err
	}
	return reader, disc, true, nil
}

// WriteRepaired writes the CHD in content with its stored hashes corrected. Only the header
// changes. A panic in the library is returned as an error, as by Check.
func (images Images) WriteRepaired(ctx context.Context, content io.ReaderAt, size int64, out io.Writer) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("repairing a chd panicked: %v", value)
		}
	}()
	reader, err := chd.Open(content, size)
	if err != nil {
		return err
	}
	hashes, offset, err := reader.CorrectHashes(ctx, backgroundWorkers())
	if err != nil {
		return err
	}
	rest := offset + int64(len(hashes))
	_, err = io.Copy(out, io.MultiReader(
		io.NewSectionReader(content, 0, offset), bytes.NewReader(hashes), io.NewSectionReader(content, rest, size-rest),
	))
	return err
}

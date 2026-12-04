// Package discimage adapts the CHD reader and the chdman-go library to the disc service.
package discimage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/chd"
)

// Hasher computes the hash bundle that identifies content.
type Hasher interface {
	NewDigest() romdomain.Digest
}

// Images reads CHD images with the built-in reader.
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
		written, err := reader.ExtractTrack(track, digest)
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
			_, err := reader.ExtractTrack(track, writer)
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
	_, err = reader.ExtractTrack(disc.Tracks[number-1], out)
	return err
}

// InspectDVD hashes the ISO image a DVD CHD holds and returns it as the disc's one track.
func (images Images) InspectDVD(ctx context.Context, content io.ReaderAt, size int64) (romdomain.DiscTrack, bool, error) {
	reader, ok, err := openDVD(content, size)
	if !ok || err != nil {
		return romdomain.DiscTrack{}, ok, err
	}
	defer reader.Close()
	digest := images.hasher.NewDigest()
	logical := int64(reader.Info().LogicalBytes)
	written, err := copyLogical(ctx, reader, logical, digest)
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
	defer reader.Close()
	_, err = copyLogical(ctx, reader, int64(reader.Info().LogicalBytes), out)
	return err
}

// copyLogical copies the first size bytes of reader to out, stopping when ctx ends.
func copyLogical(ctx context.Context, reader io.ReaderAt, size int64, out io.Writer) (int64, error) {
	buffer := make([]byte, 1<<20)
	var written int64
	for written < size {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		chunk := buffer[:min(int64(len(buffer)), size-written)]
		read, err := reader.ReadAt(chunk, written)
		if read < len(chunk) {
			if err == nil || errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return written, err
		}
		if _, err := out.Write(chunk); err != nil {
			return written, err
		}
		written += int64(len(chunk))
	}
	return written, nil
}

// chdMagic begins every CHD.
var chdMagic = []byte("MComprHD")

// openDVD opens content as a DVD CHD; ok is false for anything else.
func openDVD(content io.ReaderAt, size int64) (*chdman.Reader, bool, error) {
	magic := make([]byte, len(chdMagic))
	if size < int64(len(magic)) {
		return nil, false, nil
	}
	if _, err := content.ReadAt(magic, 0); err != nil {
		return nil, false, err
	}
	if !bytes.Equal(magic, chdMagic) {
		return nil, false, nil
	}
	reader, err := chdman.NewReader(content, size)
	if err != nil {
		// Not this reader's to judge: a CHD it cannot open is not taken for a DVD.
		return nil, false, nil
	}
	if reader.Info().Disc != chdman.DiscDVD {
		reader.Close()
		return nil, false, nil
	}
	if reader.Info().LogicalBytes%romdomain.ISOSectorBytes != 0 {
		reader.Close()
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

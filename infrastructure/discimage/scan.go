package discimage

import (
	"context"
	"errors"
	"fmt"
	"io"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/chd"
)

// Scan reads a CHD once, decompressing it a single time for both its check against its own
// hashes and its tracks' hashes. It gives what Check, Inspect and InspectDVD would.
func (images Images) Scan(ctx context.Context, content io.ReaderAt, size int64, base string) (scan discs.DiscScan, err error) {
	defer func() {
		if value := recover(); value != nil {
			scan, err = discs.DiscScan{}, fmt.Errorf("reading a chd panicked: %v", value)
		}
	}()
	reader, err := chd.Open(content, size)
	switch {
	case errors.Is(err, chd.ErrNotCHD):
		return discs.DiscScan{}, nil
	case errors.Is(err, chd.ErrUnsupported), errors.Is(err, chd.ErrCorrupt):
		scan.Check = romdomain.CHDCheckUnavailable
		if errors.Is(err, chd.ErrCorrupt) {
			scan.Check = romdomain.CHDCheckDamaged
		}
		if disc := discOf(content, size); disc {
			scan.ReadErr = err
		}
		return scan, nil
	case err != nil:
		return discs.DiscScan{}, err
	}

	out, finish := io.Writer(io.Discard), func() error { return nil }
	var disc *chd.Disc
	var digest romdomain.Digest
	info := reader.Info()
	switch {
	case reader.IsCD():
		if disc, scan.ReadErr = reader.Disc(); scan.ReadErr != nil {
			disc = nil
			break
		}
		var tracks []romdomain.DiscTrack
		var current romdomain.Digest
		splitter := disc.Splitter(func(chd.Track) io.Writer {
			current = images.hasher.NewDigest()
			return current
		}, func(track chd.Track, written int64) error {
			hash, err := current.Sum()
			if err != nil {
				return err
			}
			tracks = append(tracks, romdomain.DiscTrack{
				Number: track.Number, Mode: track.CueMode(), SectorBytes: track.SectorBytes,
				Frames: track.FileFrames(), Pregap: track.Pregap, PregapStored: track.PregapStored,
				Postgap: track.Postgap, Size: written, Hash: hash, Filename: disc.TrackFileName(base, track),
			})
			return nil
		})
		out = splitter
		finish = func() error {
			if err := splitter.Close(); err != nil {
				return err
			}
			scan.Format, scan.Tracks = romdomain.FormatCHD, tracks
			return nil
		}
	case info.Disc == chdman.DiscDVD && info.LogicalBytes%romdomain.ISOSectorBytes != 0:
		scan.ReadErr = fmt.Errorf("discimage: a DVD CHD of %d bytes is not whole sectors", info.LogicalBytes)
	case info.Disc == chdman.DiscDVD:
		digest = images.hasher.NewDigest()
		out = digest
		finish = func() error {
			hash, err := digest.Sum()
			if err != nil {
				return err
			}
			scan.Format, scan.Tracks = romdomain.FormatDVD, []romdomain.DiscTrack{romdomain.ISOTrack(int64(info.LogicalBytes), hash)}
			return nil
		}
	}

	status, err := reader.Scan(ctx, backgroundWorkers(), out)
	switch {
	case errors.Is(err, chd.ErrUnsupported):
		scan.Check = romdomain.CHDCheckUnavailable
	case errors.Is(err, chd.ErrCorrupt):
		scan.Check = romdomain.CHDCheckDamaged
	case err != nil:
		return discs.DiscScan{}, err
	case status == chdman.VerifyOK:
		scan.Check = romdomain.CHDCheckOK
	case status == chdman.VerifyMismatch:
		scan.Check = romdomain.CHDCheckMismatch
	default:
		scan.Check = romdomain.CHDCheckUnavailable
	}
	if err != nil {
		if disc != nil || digest != nil {
			scan.ReadErr = err
		}
		return scan, nil
	}
	if err := finish(); err != nil {
		scan.Format, scan.Tracks, scan.ReadErr = "", nil, err
	}
	return scan, nil
}

// discOf reports whether a CHD that cannot be opened says, in its metadata tags, that it holds a
// CD or DVD; reading it is then an error worth logging.
func discOf(content io.ReaderAt, size int64) bool {
	_, _, ok, _ := openDisc(content, size)
	return ok
}

package chd

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"io"
	"slices"

	chdman "github.com/lcmps/chdman-go"
)

// Scan writes the CHD's whole content to out, in order, decompressing on workers goroutines,
// and compares it with the hashes stored in the CHD as it goes, as chdman verify does. It so
// reads the content once for both. out must not keep or change what it is given.
func (reader *Reader) Scan(ctx context.Context, workers int, out io.Writer) (chdman.VerifyStatus, error) {
	raw := sha1.New()
	if _, err := Copy(ctx, io.MultiWriter(raw, out), reader, 0, int64(reader.info.LogicalBytes), int(reader.info.HunkBytes), workers, nil); err != nil {
		return 0, err
	}
	storedRaw, _ := hex.DecodeString(reader.info.RawSHA1)
	if len(storedRaw) != sha1.Size || bytes.Equal(storedRaw, make([]byte, sha1.Size)) {
		return chdman.VerifyNotVerifiable, nil
	}
	rawSum := raw.Sum(nil)
	overall := overallSHA1(rawSum, reader.info.Metadata)
	if bytes.Equal(rawSum, storedRaw) && hex.EncodeToString(overall) == reader.info.SHA1 {
		return chdman.VerifyOK, nil
	}
	return chdman.VerifyMismatch, nil
}

// overallSHA1 is the SHA-1 a CHD's header stores of its content and metadata together: that of
// the content's SHA-1 followed by the sorted tag and SHA-1 of each checksummed metadata entry,
// as MAME's compute_overall_sha1 makes it.
func overallSHA1(raw []byte, metadata []chdman.MetadataInfo) []byte {
	var records [][]byte
	for _, entry := range metadata {
		if entry.Checksum {
			sum := sha1.Sum(entry.Data)
			records = append(records, append([]byte(entry.Tag), sum[:]...))
		}
	}
	slices.SortFunc(records, bytes.Compare)
	hash := sha1.New()
	hash.Write(raw)
	for _, record := range records {
		hash.Write(record)
	}
	return hash.Sum(nil)
}

// TrackSplitter takes a CD's content as Scan writes it and writes each track's file to the
// writer open gives for it, as ExtractTrack would. done is told of each track once all of it was
// written, in order.
type TrackSplitter struct {
	disc    *Disc
	open    func(Track) io.Writer
	done    func(Track, int64) error
	offset  int64
	current int
	writer  io.Writer
	written int64
	scratch []byte
}

func (disc *Disc) Splitter(open func(Track) io.Writer, done func(track Track, written int64) error) *TrackSplitter {
	return &TrackSplitter{disc: disc, open: open, done: done}
}

func (splitter *TrackSplitter) Write(content []byte) (int, error) {
	start, end := splitter.offset, splitter.offset+int64(len(content))
	splitter.offset = end
	for splitter.current < len(splitter.disc.Tracks) {
		track := splitter.disc.Tracks[splitter.current]
		from, to := int64(track.chdFrame)*frameBytes, int64(track.chdFrame+track.FileFrames())*frameBytes
		if from >= end {
			break
		}
		if low, high := max(from, start), min(to, end); low < high {
			if splitter.writer == nil {
				splitter.writer = splitter.open(track)
			}
			// fileContent works in place, and the content is not this writer's to change.
			splitter.scratch = append(splitter.scratch[:0], content[low-start:high-start]...)
			count, err := splitter.writer.Write(track.fileContent(splitter.scratch))
			splitter.written += int64(count)
			if err != nil {
				return len(content), err
			}
		}
		if to > end {
			break
		}
		if err := splitter.finish(track); err != nil {
			return len(content), err
		}
	}
	return len(content), nil
}

func (splitter *TrackSplitter) finish(track Track) error {
	if splitter.writer == nil {
		splitter.writer = splitter.open(track) // a track of no frames
	}
	err := splitter.done(track, splitter.written)
	splitter.current++
	splitter.writer, splitter.written = nil, 0
	return err
}

// Close reports a track the content ended before.
func (splitter *TrackSplitter) Close() error {
	if splitter.current < len(splitter.disc.Tracks) {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// Package chd reads the track layout of CD and GD-ROM images in MAME's CHD (Compressed Hunks of
// Data) format, version 5, and extracts their tracks exactly as chdman extractcd does, so their
// hashes match the disc databases. The chdman-go library decompresses them.
//
// The track handling is ported from MAME's cdrom.cpp and chdman.cpp (BSD-3-Clause).
package chd

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	chdman "github.com/lcmps/chdman-go"
)

var (
	// ErrNotCHD reports content that is not a CHD image.
	ErrNotCHD = errors.New("chd: not a CHD image")
	// ErrUnsupported reports a valid CHD this reader cannot read: an older version, one that
	// depends on a parent image, or an unsupported codec.
	ErrUnsupported = errors.New("chd: unsupported CHD")
	// ErrCorrupt reports a CHD whose structure or data fails its checks.
	ErrCorrupt = errors.New("chd: corrupt CHD")
)

// magic begins every CHD.
var magic = []byte("MComprHD")

// Reader reads a CHD's content and track layout. Its methods are safe for concurrent use when
// the source's ReadAt is, as it is for files.
type Reader struct {
	image *chdman.Reader
	info  chdman.Info
}

// Open reads the header and map of the CHD in source, which is size bytes long.
func Open(source io.ReaderAt, size int64) (*Reader, error) {
	start := make([]byte, len(magic))
	if size < int64(len(start)) {
		return nil, ErrNotCHD
	}
	if _, err := source.ReadAt(start, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !bytes.Equal(start, magic) {
		return nil, ErrNotCHD
	}
	image, err := chdman.NewReader(source, size)
	if err != nil {
		return nil, readError(err)
	}
	return &Reader{image: image, info: image.Info()}, nil
}

// Info describes the CHD.
func (reader *Reader) Info() chdman.Info { return reader.info }

// ReadAt reads the CHD's uncompressed content, checking the CRC of every hunk it reads.
func (reader *Reader) ReadAt(content []byte, offset int64) (int, error) {
	read, err := reader.image.ReadAt(content, offset)
	if err != nil && err != io.EOF {
		err = readError(err)
	}
	return read, err
}

// ReadUserData reads the 2048 bytes of user data of a CD's or DVD's sector lba into sector.
func (reader *Reader) ReadUserData(lba uint32, sector []byte) error {
	_, err := reader.image.ReadUserData(lba, sector, chdman.ReadOptions{})
	return readError(err)
}

// Verify compares the CHD's content with the hashes stored in it, decompressing on workers
// goroutines. A mismatch is a status, not an error.
func (reader *Reader) Verify(ctx context.Context, workers int) (chdman.VerifyStatus, error) {
	result, err := reader.image.Verify(ctx, chdman.VerifyOptions{Workers: workers})
	if errors.Is(err, chdman.ErrHashMismatch) {
		return chdman.VerifyMismatch, nil
	}
	return result.Status, readError(err)
}

// hashOffset is where a CHD's header stores the SHA-1 of its content, followed by that of the
// content and metadata together.
const hashOffset = 64

// CorrectHashes returns the hashes the CHD should store, as they are laid out in its header, and
// their offset there. It reads the whole CHD, which must be readable and store hashes.
func (reader *Reader) CorrectHashes(ctx context.Context, workers int) ([]byte, int64, error) {
	result, err := reader.image.Verify(ctx, chdman.VerifyOptions{Workers: workers})
	if err != nil && !errors.Is(err, chdman.ErrHashMismatch) {
		return nil, 0, readError(err)
	}
	hashes, err := hex.DecodeString(result.ActualRawSHA1 + result.ActualSHA1)
	if err != nil || len(hashes) != 2*sha1.Size {
		return nil, 0, fmt.Errorf("%w: it stores no hashes", ErrUnsupported)
	}
	return hashes, hashOffset, nil
}

// metadata returns the data of every metadata entry with tag, in order.
func (reader *Reader) metadata(tag string) [][]byte {
	var found [][]byte
	for _, entry := range reader.info.Metadata {
		if entry.Tag == tag {
			found = append(found, entry.Data)
		}
	}
	return found
}

// readError marks the library's errors about the CHD itself with this package's; others, such as
// the source's own, are returned as they are.
func readError(err error) error {
	switch {
	case errors.Is(err, chdman.ErrUnsupportedVersion):
		return fmt.Errorf("%w (only version 5 is read; convert it with chdman copy): %w", ErrUnsupported, err)
	case errors.Is(err, chdman.ErrParentRequired), errors.Is(err, chdman.ErrUnsupportedCodec):
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	case errors.Is(err, chdman.ErrCorruptData):
		return fmt.Errorf("%w: %w", ErrCorrupt, err)
	}
	return err
}

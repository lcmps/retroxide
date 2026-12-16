package dat

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// MaxUnpacked bounds how much a DAT may hold once unzipped. A variable, so tests can lower it.
var MaxUnpacked int64 = 512 << 20

// ErrTooLarge reports a DAT larger than MaxUnpacked.
var ErrTooLarge = errors.New("the DAT is too large")

// Open opens the DAT at path, which may be a zip holding one .dat or .xml file, as DAT-o-MATIC
// serves them. Reading more than MaxUnpacked from it fails with ErrTooLarge.
func Open(filePath string) (io.ReadCloser, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	magic := make([]byte, 4)
	read, _ := io.ReadFull(file, magic)
	if read == 4 && string(magic) == "PK\x03\x04" {
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return nil, err
		}
		archive, err := zip.NewReader(file, info.Size())
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("the zip cannot be read: %w", err)
		}
		var found *zip.File
		for _, entry := range archive.File {
			extension := strings.ToLower(path.Ext(entry.Name))
			if entry.FileInfo().IsDir() || (extension != ".dat" && extension != ".xml") {
				continue
			}
			if found != nil {
				file.Close()
				return nil, errors.New("the zip holds more than one DAT; upload one at a time")
			}
			found = entry
		}
		if found == nil {
			file.Close()
			return nil, errors.New("the zip holds no .dat or .xml file")
		}
		inner, err := found.Open()
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("the zip cannot be read: %w", err)
		}
		return &capped{reader: inner, left: MaxUnpacked, closers: []io.Closer{inner, file}}, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, err
	}
	return &capped{reader: file, left: MaxUnpacked, closers: []io.Closer{file}}, nil
}

// capped reads until left runs out, then fails rather than stopping quietly, so a DAT cut off
// at the limit is never mistaken for a whole one.
type capped struct {
	reader  io.Reader
	left    int64
	closers []io.Closer
}

func (reader *capped) Read(buffer []byte) (int, error) {
	if reader.left <= 0 {
		// Anything more is over the limit.
		var probe [1]byte
		read, err := reader.reader.Read(probe[:])
		if read > 0 {
			return 0, ErrTooLarge
		}
		return 0, err
	}
	if int64(len(buffer)) > reader.left {
		buffer = buffer[:reader.left]
	}
	read, err := reader.reader.Read(buffer)
	reader.left -= int64(read)
	return read, err
}

func (reader *capped) Close() error {
	var errs []error
	for _, closer := range reader.closers {
		errs = append(errs, closer.Close())
	}
	return errors.Join(errs...)
}

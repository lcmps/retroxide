package dat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/lcmps/retroxide/application/fault"
	datdomain "github.com/lcmps/retroxide/domain/dat"
)

// MaxUpload is the largest DAT, or zip of one, that can be uploaded.
var MaxUpload int64 = 128 << 20

// Files reads DAT files, and keeps uploaded ones in a folder until they are imported.
type Files struct {
	dir string
}

func NewFiles(uploadDir string) *Files {
	return &Files{dir: uploadDir}
}

// Read parses the DAT at path, calling visit for each game, until done or ctx ends.
func (files *Files) Read(ctx context.Context, filePath string, visit func(datdomain.Game, []datdomain.Entry) error) (datdomain.Header, error) {
	reader, err := Open(filePath)
	if err != nil {
		return datdomain.Header{}, err
	}
	defer reader.Close()
	return Parse(contextReader{ctx: ctx, reader: reader}, visit)
}

// Digest is the SHA-256 of the file at path.
func (files *Files) Digest(filePath string) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// Save writes an upload to a temporary file in the upload folder, refusing more than MaxUpload
// bytes, and returns its path.
func (files *Files) Save(reader io.Reader) (string, error) {
	if err := os.MkdirAll(files.dir, 0o755); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(files.dir, ".upload-*")
	if err != nil {
		return "", err
	}
	written, copyErr := io.Copy(file, io.LimitReader(reader, MaxUpload+1))
	if err := errors.Join(copyErr, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	if written > MaxUpload {
		_ = os.Remove(file.Name())
		return "", fault.UploadTooLarge(written, MaxUpload)
	}
	return file.Name(), nil
}

// Keep files a saved upload under the DAT's ID, to be imported.
func (files *Files) Keep(temporary string, id int64) (string, error) {
	target := files.Path(id)
	if err := os.Rename(temporary, target); err != nil {
		return "", fmt.Errorf("keeping the uploaded DAT: %w", err)
	}
	return target, nil
}

// Path is where the upload of DAT id is kept.
func (files *Files) Path(id int64) string {
	return filepath.Join(files.dir, strconv.FormatInt(id, 10)+".dat")
}

// Discard removes an uploaded file, kept or not.
func (files *Files) Discard(filePath string) {
	if filePath != "" {
		_ = os.Remove(filePath)
	}
}

// contextReader stops reading once ctx ends, so a long import stops with the server.
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

// GuessPlatform names the platform a DAT is for from its header name, or "".
func (files *Files) GuessPlatform(name string) string { return GuessPlatform(name) }

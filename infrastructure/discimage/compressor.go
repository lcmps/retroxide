package discimage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"strings"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
)

// Compressor makes CHD images with the chdman-go library, so nothing has to be installed.
type Compressor struct {
	createCD  func(ctx context.Context, cuePath, outPath string, options chdman.CreateOptions) (chdman.CreateResult, error)
	createDVD func(ctx context.Context, isoPath, outPath string, options chdman.CreateOptions) (chdman.CreateResult, error)
}

var (
	_ discs.Compressor    = Compressor{}
	_ discs.DVDCompressor = Compressor{}
	_ discs.Recompressor  = Compressor{}
)

// NewCompressor returns a compressor using chdman's default codecs: for CDs LZMA, deflate, and
// FLAC for audio; for DVDs LZMA, deflate, Huffman, and FLAC.
func NewCompressor() Compressor {
	return Compressor{createCD: chdman.CreateCD, createDVD: chdman.CreateDVD}
}

// Compress makes a CHD at output from the CUE sheet at sheetPath and the track files beside it.
// progress, if set, is told how many bytes of the disc are done. The library runs inside the
// server, so a panic in it is returned as an error.
func (compressor Compressor) Compress(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) error {
	return create(ctx, "createcd", compressor.createCD, sheetPath, output, progress)
}

// CompressDVD makes a DVD CHD at output from the ISO image at isoPath, as chdman createdvd
// does. progress, if set, is told how many bytes of the image are done. A panic in the library
// is returned as an error.
func (compressor Compressor) CompressDVD(ctx context.Context, isoPath, output string, progress func(done, total uint64)) error {
	return create(ctx, "createdvd", compressor.createDVD, isoPath, output, progress)
}

// create runs one of chdman's create commands, named command in its errors, and logs its warnings.
func create(ctx context.Context, command string, run func(context.Context, string, string, chdman.CreateOptions) (chdman.CreateResult, error), input, output string, progress func(done, total uint64)) (err error) {
	defer recoverPanic(&err)
	result, err := run(ctx, input, output, chdman.CreateOptions{Workers: backgroundWorkers(), Progress: progress})
	if err != nil {
		return fmt.Errorf("%s: %w", command, err)
	}
	logWarnings(ctx, result)
	return nil
}

// recoverPanic turns a panic in the library into the returned error.
func recoverPanic(err *error) {
	if value := recover(); value != nil {
		*err = fmt.Errorf("chd compression panicked: %v", value)
	}
}

// Recompress makes a CHD at output from the CD or DVD CHD at source, as chdman copy does with its
// default codecs. A panic in the library is returned as an error.
func (compressor Compressor) Recompress(ctx context.Context, source, output string, progress func(done, total uint64)) (err error) {
	defer recoverPanic(&err)
	before, err := chdman.Open(source)
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	stored := before.Info().RawSHA1
	if err := before.Close(); err != nil {
		return err
	}
	result, err := chdman.Copy(ctx, source, output, chdman.CreateOptions{Workers: backgroundWorkers(), Progress: progress})
	if err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	logWarnings(ctx, result)
	// An uncompressed CHD stores no hash, which reads as zeros.
	if strings.Trim(stored, "0") != "" && result.RawSHA1 != stored {
		return errors.New("the stored CHD does not match its own hash, so it may be damaged; it is kept as it was")
	}
	return nil
}

func logWarnings(ctx context.Context, result chdman.CreateResult) {
	for _, warning := range result.Warnings {
		slog.WarnContext(ctx, "chd compression warning", "kind", warning.Kind, "track", warning.Track, "message", warning.Message)
	}
}

// backgroundWorkers is how many goroutines compress a disc, or read one back to check it.
func backgroundWorkers() int { return workersFor(runtime.GOMAXPROCS(0)) }

// workersFor leaves a core free so the server stays responsive during background work on discs.
// It follows GOMAXPROCS rather than the CPU count, which ignores a container's CPU limit.
func workersFor(procs int) int {
	return max(1, procs-1)
}

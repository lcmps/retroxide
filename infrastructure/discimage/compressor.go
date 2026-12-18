package discimage

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"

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
)

// NewCompressor returns a compressor using chdman's default codecs: for CDs LZMA, deflate, and
// FLAC for audio; for DVDs LZMA, deflate, Huffman, and FLAC.
func NewCompressor() Compressor {
	return Compressor{createCD: chdman.CreateCD, createDVD: chdman.CreateDVD}
}

// Compress makes a CHD at output from the CUE sheet at sheetPath and the track files beside it.
// progress, if set, is told how many bytes of the disc are done. The library runs inside the
// server, so a panic in it is returned as an error.
func (compressor Compressor) Compress(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("chd compression panicked: %v", value)
		}
	}()
	result, err := compressor.createCD(ctx, sheetPath, output, chdman.CreateOptions{Workers: backgroundWorkers(), Progress: progress})
	if err != nil {
		return fmt.Errorf("createcd: %w", err)
	}
	logWarnings(ctx, result)
	return nil
}

// CompressDVD makes a DVD CHD at output from the ISO image at isoPath, as chdman createdvd
// does. progress, if set, is told how many bytes of the image are done. A panic in the library
// is returned as an error.
func (compressor Compressor) CompressDVD(ctx context.Context, isoPath, output string, progress func(done, total uint64)) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("chd compression panicked: %v", value)
		}
	}()
	result, err := compressor.createDVD(ctx, isoPath, output, chdman.CreateOptions{Workers: backgroundWorkers(), Progress: progress})
	if err != nil {
		return fmt.Errorf("createdvd: %w", err)
	}
	logWarnings(ctx, result)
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

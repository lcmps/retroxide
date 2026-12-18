package chd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
)

// pieceBytes is about how much content a worker reads at a time: many hunks, so handing out
// pieces costs little next to decompressing them.
const pieceBytes = 1 << 20

// piece is a stretch of content read by a worker.
type piece struct {
	content []byte
	err     error
}

// Copy writes length bytes of source from offset on to out, in order, decompressing on workers
// goroutines at once. blockBytes is the size of source's hunks: pieces begin and end on them, so
// none is decompressed twice. convert, if set, turns a piece's content into what is written; it
// may reuse the piece's memory. At most two pieces a worker wait to be written, so a slow out
// holds the workers back. Copy returns how many bytes it wrote, once every worker has stopped.
func Copy(ctx context.Context, out io.Writer, source io.ReaderAt, offset, length int64, blockBytes, workers int, convert func([]byte) []byte) (int64, error) {
	if length <= 0 {
		return 0, ctx.Err()
	}
	if blockBytes <= 0 {
		return 0, errors.New("chd: the block size must be positive")
	}
	size := int64(max(1, pieceBytes/blockBytes)) * int64(blockBytes)
	first, end := offset/size, offset+length
	count := (end-1)/size - first + 1
	workers = int(min(int64(max(workers, 1)), count))

	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	type job struct {
		index  int64
		result chan piece
	}
	jobs := make(chan job)
	// queued holds each piece's result in order; its capacity bounds the pieces in memory.
	queued := make(chan chan piece, workers*2)
	buffers := sync.Pool{New: func() any { return new(make([]byte, size)) }}

	wg.Go(func() {
		defer close(queued)
		defer close(jobs)
		for index := first; index < first+count; index++ {
			result := make(chan piece, 1)
			select {
			case queued <- result:
			case <-ctx.Done():
				return
			}
			select {
			case jobs <- job{index: index, result: result}:
			case <-ctx.Done():
				return
			}
		}
	})
	for range workers {
		wg.Go(func() {
			for next := range jobs {
				start := max(offset, next.index*size)
				buffer := *buffers.Get().(*[]byte)
				next.result <- readPiece(source, buffer[:min(end, (next.index+1)*size)-start], start, convert)
			}
		})
	}

	var written int64
	for result := range queued {
		var read piece
		select {
		case read = <-result:
		case <-ctx.Done():
			return written, ctx.Err()
		}
		if read.err != nil {
			return written, read.err
		}
		count, err := out.Write(read.content)
		written += int64(count)
		if err != nil {
			return written, err
		}
		buffer := read.content[:0]
		if int64(cap(buffer)) >= size {
			buffer = buffer[:size]
			buffers.Put(&buffer)
		}
	}
	return written, ctx.Err()
}

// readPiece fills buffer from source. It runs on a worker, where a panic over a malformed image
// would end the server, so one is returned as an error.
func readPiece(source io.ReaderAt, buffer []byte, offset int64, convert func([]byte) []byte) (read piece) {
	defer func() {
		if value := recover(); value != nil {
			read = piece{err: fmt.Errorf("%w: reading it panicked: %v", ErrCorrupt, value)}
		}
	}()
	if count, err := source.ReadAt(buffer, offset); count < len(buffer) {
		if err == nil || errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return piece{err: err}
	}
	if convert != nil {
		buffer = convert(buffer)
	}
	return piece{content: buffer}
}

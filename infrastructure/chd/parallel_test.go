package chd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"testing"
	"testing/synctest"
)

func randomContent(size int) []byte {
	random := rand.New(rand.NewPCG(3, 4))
	content := make([]byte, size)
	for index := range content {
		content[index] = byte(random.Uint32())
	}
	return content
}

func TestCopyKeepsOrderAtAnyOffset(t *testing.T) {
	const block = 19584 // a CD hunk: pieces are not a power of two
	content := randomContent(5*pieceBytes + 777)
	for _, stretch := range [][2]int{
		{0, len(content)}, {0, 1}, {1, len(content) - 1}, {block - 1, 2}, {2448, 3 * pieceBytes},
		{pieceBytes, pieceBytes}, {len(content) - 1, 1}, {100, 0},
	} {
		for _, workers := range []int{0, 1, 4, 15} {
			offset, length := stretch[0], stretch[1]
			var out bytes.Buffer
			written, err := Copy(context.Background(), &out, bytes.NewReader(content), int64(offset), int64(length), block, workers, nil)
			if err != nil || written != int64(length) || !bytes.Equal(out.Bytes(), content[offset:offset+length]) {
				t.Errorf("offset %d, length %d, %d workers: wrote %d, %v", offset, length, workers, written, err)
			}
		}
	}
}

// readerAt is a source whose reads a test decides.
type readerAt func(content []byte, offset int64) (int, error)

func (read readerAt) ReadAt(content []byte, offset int64) (int, error) { return read(content, offset) }

func TestCopyReturnsTheFirstFailureInOrder(t *testing.T) {
	failure := errors.New("the disk went away")
	zeros := func(content []byte, _ int64) (int, error) { return len(content), nil }
	for name, test := range map[string]struct {
		source readerAt
		want   error
	}{
		"read error": {func(content []byte, offset int64) (int, error) {
			if offset >= 2*pieceBytes {
				return 0, failure
			}
			return zeros(content, offset)
		}, failure},
		"too short": {func(content []byte, offset int64) (int, error) {
			if offset >= 2*pieceBytes {
				return 0, io.EOF
			}
			return zeros(content, offset)
		}, io.ErrUnexpectedEOF},
		"panic": {func(content []byte, offset int64) (int, error) {
			if offset >= 2*pieceBytes {
				panic("malformed")
			}
			return zeros(content, offset)
		}, ErrCorrupt},
	} {
		written, err := Copy(context.Background(), io.Discard, test.source, 0, 8*pieceBytes, 2048, 4, nil)
		if !errors.Is(err, test.want) || written != 2*pieceBytes {
			t.Errorf("%s: wrote %d, %v; want the two good pieces, then %v", name, written, err, test.want)
		}
	}
}

// writerFunc is an out whose writes a test decides.
type writerFunc func(content []byte) (int, error)

func (write writerFunc) Write(content []byte) (int, error) { return write(content) }

func TestCopyStopsWhenCancelled(t *testing.T) {
	// The bubble fails the test if a goroutine outlives Copy.
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		source := readerAt(func(content []byte, _ int64) (int, error) { return len(content), nil })
		written, err := Copy(ctx, writerFunc(func(content []byte) (int, error) {
			cancel()
			return len(content), nil
		}), source, 0, 1000*pieceBytes, 2048, 4, nil)
		if !errors.Is(err, context.Canceled) || written > 20*pieceBytes {
			t.Fatalf("wrote %d, %v; want an early context.Canceled", written, err)
		}
	})
}

// A slow download must not have the whole disc decompressed into memory ahead of it.
func TestCopyWaitsForASlowWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reads := make(chan struct{}, 1000)
		source := readerAt(func(content []byte, _ int64) (int, error) {
			reads <- struct{}{}
			return len(content), nil
		})
		first := true
		if _, err := Copy(t.Context(), writerFunc(func(content []byte) (int, error) {
			if first {
				first = false
				synctest.Wait()
				if ahead := len(reads); ahead > 4*3+1 {
					t.Errorf("%d pieces were read ahead of the first write", ahead)
				}
			}
			return len(content), nil
		}), source, 0, 100*pieceBytes, 2048, 4, nil); err != nil {
			t.Fatal(err)
		}
	})
}

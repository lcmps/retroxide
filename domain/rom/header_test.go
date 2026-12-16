package rom

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"testing"
)

func headered(header []byte, headerSize int, body []byte) []byte {
	file := make([]byte, headerSize)
	copy(file, header)
	return append(file, body...)
}

func TestHeaderRules(t *testing.T) {
	body := bytes.Repeat([]byte{0xa5, 0x5a, 0x01}, 4096)
	a7800 := append([]byte{1}, []byte("ATARI7800")...)
	for _, check := range []struct {
		platform string
		file     []byte
		want     int
	}{
		{"nes", headered([]byte("NES\x1a"), 16, body), 16},
		{"fds", headered([]byte("FDS\x1a"), 16, body), 16},
		{"a7800", headered(a7800, 128, body), 128},
		{"lynx", headered([]byte("LYNX"), 64, body), 64},
		{"snes", headered(nil, 512, make([]byte, 4096)), 512},
		// Headerless files, and files of other platforms, have none.
		{"nes", body, 0},
		{"a7800", body, 0},
		{"snes", make([]byte, 4096), 0},
		{"gb", headered([]byte("NES\x1a"), 16, body), 0},
		// A file too short for its header is all header: there is nothing to hash.
		{"lynx", []byte("LYNX"), 0},
		{"nes", []byte("NES\x1a\x01"), 0},
	} {
		size := int64(len(check.file))
		probe := check.file[:min(len(check.file), HeaderProbe)]
		if got := HeaderSize(check.platform, probe, size); got != check.want {
			t.Errorf("%s (%d bytes): header %d, want %d", check.platform, size, got, check.want)
			continue
		}
		hash, err := HeaderlessDigest(check.platform, bytes.NewReader(check.file), size)
		if err != nil {
			t.Fatal(err)
		}
		if check.want == 0 {
			if hash != (HeaderlessHash{}) {
				t.Errorf("%s: headerless hash %+v for a file without a header", check.platform, hash)
			}
			continue
		}
		wantSHA := sha1.Sum(check.file[check.want:])
		wantCRC := fmt.Sprintf("%08x", crc32.ChecksumIEEE(check.file[check.want:]))
		if hash.Skipped != check.want || hash.SHA1 != hex.EncodeToString(wantSHA[:]) || hash.CRC32 != wantCRC {
			t.Errorf("%s: %+v", check.platform, hash)
		}
	}
}

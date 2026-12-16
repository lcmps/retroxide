package rom

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
)

// HeaderProbe is how much of a file HeaderSize needs to see.
const HeaderProbe = 16

// headerPlatforms are the platforms whose dumps may carry a header that No-Intro's DATs leave
// out: iNES and fwNES headers, A78 and LNX headers, and the SNES copier header.
var headerPlatforms = map[string]bool{"nes": true, "fds": true, "a7800": true, "lynx": true, "snes": true}

// HasHeaderRules reports whether platform's files may carry a header.
func HasHeaderRules(platform string) bool { return headerPlatforms[platform] }

// HeaderSize returns how many bytes of header a file of platform starts with, judging by its
// first HeaderProbe bytes and its size, or 0 when it has none.
func HeaderSize(platform string, head []byte, size int64) int {
	header := 0
	switch platform {
	case "nes":
		if bytes.HasPrefix(head, []byte("NES\x1a")) {
			header = 16
		}
	case "fds":
		if bytes.HasPrefix(head, []byte("FDS\x1a")) {
			header = 16
		}
	case "a7800":
		if len(head) >= 10 && string(head[1:10]) == "ATARI7800" {
			header = 128
		}
	case "lynx":
		if bytes.HasPrefix(head, []byte("LYNX")) {
			header = 64
		}
	case "snes":
		// A copier header makes the size 512 bytes over a whole number of kilobytes.
		if size%1024 == 512 {
			header = 512
		}
	}
	if int64(header) >= size {
		return 0
	}
	return header
}

// HeaderlessHash is a file's hash without its header.
type HeaderlessHash struct {
	// Skipped is the header's size; 0 means the file has none, and the hashes are empty.
	Skipped int
	SHA1    string
	CRC32   string
}

// HeaderlessDigest hashes content, a file of platform of size bytes, from the end of its header.
func HeaderlessDigest(platform string, content io.Reader, size int64) (HeaderlessHash, error) {
	if !HasHeaderRules(platform) {
		return HeaderlessHash{}, nil
	}
	head := make([]byte, HeaderProbe)
	read, err := io.ReadFull(content, head)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return HeaderlessHash{}, fmt.Errorf("reading the header: %w", err)
	}
	head = head[:read]
	skip := HeaderSize(platform, head, size)
	if skip == 0 {
		return HeaderlessHash{}, nil
	}
	sha, checksum := sha1.New(), crc32.NewIEEE()
	writer := io.MultiWriter(sha, checksum)
	if skip < len(head) {
		writer.Write(head[skip:])
	} else if _, err := io.CopyN(io.Discard, content, int64(skip-len(head))); err != nil {
		return HeaderlessHash{}, fmt.Errorf("skipping the header: %w", err)
	}
	if _, err := io.Copy(writer, content); err != nil {
		return HeaderlessHash{}, fmt.Errorf("hashing without the header: %w", err)
	}
	return HeaderlessHash{Skipped: skip, SHA1: hex.EncodeToString(sha.Sum(nil)), CRC32: hex.EncodeToString(checksum.Sum(nil))}, nil
}

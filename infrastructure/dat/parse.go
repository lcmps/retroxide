// Package dat reads ROM DATs in the two formats in use: clrmamepro's text format, which
// libretro's copies use, and Logiqx XML, which No-Intro's DAT-o-MATIC and redump.org serve.
// Both are read as a stream, one game at a time, so a large DAT never sits whole in memory.
package dat

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

const (
	// MaxNameLength is the longest game or file name accepted.
	MaxNameLength = 255
	// maxDepth is the deepest nesting of blocks or elements accepted.
	maxDepth = 16
	// maxToken bounds one word or quoted value.
	maxToken = 64 << 10
)

// MaxEntries is the most files a DAT may list. A variable, so tests can lower it.
var MaxEntries = 500_000

// Visit is called with each game of a DAT and its files, in the order the DAT lists them.
type Visit func(game datdomain.Game, entries []datdomain.Entry) error

// ErrNoGames reports a DAT that lists no games, such as an error page.
var ErrNoGames = errors.New("the DAT lists no games")

// Parse reads a DAT in either format, calling visit for each game, and returns its header.
// A DAT that is cut short, lists no games or more than MaxEntries files, or nests too deeply is
// refused.
func Parse(reader io.Reader, visit Visit) (datdomain.Header, error) {
	buffered := bufio.NewReaderSize(reader, 64<<10)
	head, _ := buffered.Peek(512)
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	if trimmed := bytes.TrimLeft(head, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '<' {
		return parseLogiqx(buffered, visit)
	}
	return parseClrmamepro(buffered, visit)
}

// counter enforces the limits every parser shares and merges a game listed in several
// consecutive blocks, as libretro's NES DAT lists each game's headered and headerless files.
type counter struct {
	visit   Visit
	entries int
	games   int
	pending *pendingGame
}

type pendingGame struct {
	name, parent, region string
	entries              []datdomain.Entry
	serials              []string
}

// addSerial notes a product code of the game, written as the DAT does.
func (game *pendingGame) addSerial(serial string) {
	if key := romdomain.SerialKey(serial); key != "" && !slices.Contains(game.serials, key) {
		game.serials = append(game.serials, key)
	}
}

func (counter *counter) add(game pendingGame) error {
	name, entries := game.name, game.entries
	if name == "" {
		return errors.New("the DAT has a game without a name")
	}
	if len(name) > MaxNameLength {
		return fmt.Errorf("the DAT has a game name longer than %d characters", MaxNameLength)
	}
	for _, entry := range entries {
		if len(entry.Name) > MaxNameLength {
			return fmt.Errorf("the DAT has a file name longer than %d characters", MaxNameLength)
		}
	}
	counter.entries += len(entries)
	if counter.entries > MaxEntries {
		return fmt.Errorf("the DAT lists more than %d files", MaxEntries)
	}
	if counter.pending != nil && counter.pending.name == name {
		// libretro lists a disc once per serial, with the same file each time: keep one.
		for _, entry := range entries {
			if !slices.Contains(counter.pending.entries, entry) {
				counter.pending.entries = append(counter.pending.entries, entry)
			}
		}
		if counter.pending.region == "" {
			counter.pending.region = game.region
		}
		for _, serial := range game.serials {
			counter.pending.addSerial(serial)
		}
		return nil
	}
	if err := counter.flush(); err != nil {
		return err
	}
	counter.pending = &game
	return nil
}

func (counter *counter) flush() error {
	if counter.pending == nil {
		return nil
	}
	pending := counter.pending
	counter.pending = nil
	counter.games++
	game := datdomain.NewGame(pending.name, pending.parent, pending.region, pending.entries)
	game.Serials = pending.serials
	return counter.visit(game, pending.entries)
}

func (counter *counter) finish() error {
	if err := counter.flush(); err != nil {
		return err
	}
	if counter.games == 0 {
		return ErrNoGames
	}
	return nil
}

// newEntry builds a file from a DAT's fields; ok is false for one with no hash to match, such as
// a Redump "nodump".
func newEntry(name, size, crc, md5, sha1, status string) (datdomain.Entry, bool, error) {
	entry := datdomain.Entry{
		Name: name, CRC32: strings.ToLower(crc), MD5: strings.ToLower(md5), SHA1: strings.ToLower(sha1),
		Bad: strings.EqualFold(status, "baddump"),
	}
	if entry.SHA1 == "" && entry.CRC32 == "" {
		return entry, false, nil
	}
	if !isHex(entry.SHA1, 40) || !isHex(entry.CRC32, 8) || !isHex(entry.MD5, 32) {
		return entry, false, fmt.Errorf("the DAT has a malformed hash for %q", name)
	}
	if size != "" {
		bytes, err := strconv.ParseInt(size, 10, 64)
		if err != nil || bytes < 0 {
			return entry, false, fmt.Errorf("the DAT has a malformed size for %q", name)
		}
		entry.Size = bytes
	}
	return entry, true, nil
}

// isHex reports whether value is empty or length hexadecimal digits.
func isHex(value string, length int) bool {
	if value == "" {
		return true
	}
	if len(value) != length {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	return true
}

// Unquote reads a clrmamepro value, quoted or bare.
func Unquote(raw string) string {
	if value, err := strconv.Unquote(raw); err == nil {
		return value
	}
	return strings.Trim(raw, `"`)
}

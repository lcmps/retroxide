package dat

import (
	"context"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// verifyReaders is how many files' content is read at once while a page of files is checked.
// The reads wait mostly on the disk, so a few at a time keep it busy without crowding it.
const verifyReaders = 4

// readAhead is what checking a file reads of its content, read before its check comes up: the
// serial its disc carries, and its hashes without a header. Reading writes nothing, so several
// files are read at once while their checks still go one at a time.
type readAhead struct {
	// The file as it was read; a check uses the reading only while these still hold.
	storagePath, format, platform string

	serialRead bool
	serial     romdomain.DiscSerial
	serialErr  error

	hashed  bool
	hash    romdomain.HeaderlessHash
	hashErr error
}

// fits reports whether ahead was read from file as it is now. A check before it may have moved
// the file's game to another platform, whose header rules differ, or compressed the file.
func (ahead *readAhead) fits(file *VerifiableFile) bool {
	return ahead != nil && ahead.storagePath == file.StoragePath && ahead.format == file.Format && ahead.platform == file.Platform
}

// readAheadOf starts reading the files ids names, verifyReaders at a time and in order; each
// file's reading arrives on its own channel, nil when the file could not be read ahead. stop
// ends the reading and waits for it.
func (verifier *Verifier) readAheadOf(ctx context.Context, ids []string) (readings []chan *readAhead, stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	readings = make([]chan *readAhead, len(ids))
	for index := range readings {
		readings[index] = make(chan *readAhead, 1)
	}
	var reading sync.WaitGroup
	reading.Go(func() {
		slots := make(chan struct{}, verifyReaders)
		var readers sync.WaitGroup
		for index, id := range ids {
			if ctx.Err() != nil {
				readings[index] <- nil
				continue
			}
			slots <- struct{}{}
			readers.Go(func() {
				defer func() { <-slots }()
				readings[index] <- verifier.readAhead(ctx, id)
			})
		}
		readers.Wait()
	})
	return readings, func() {
		cancel()
		reading.Wait()
	}
}

// readAhead reads what checking romFileID will read of its content.
func (verifier *Verifier) readAhead(ctx context.Context, romFileID string) *readAhead {
	file, err := verifier.repository.VerifiableFile(ctx, romFileID)
	if err != nil || file == nil {
		return nil
	}
	ahead := &readAhead{storagePath: file.StoragePath, format: file.Format, platform: file.Platform}
	if verifier.needsSerial(file) {
		ahead.serial, ahead.serialErr = verifier.serials.DiscSerial(ctx, file.ID)
		ahead.serialRead = true
	}
	// A file is hashed without its header only when its check will match it against a DAT.
	if verifier.needsHeaderless(file) && !unsupported(file) {
		if active, err := verifier.repository.ActiveDAT(ctx, file.Platform); err == nil && active != nil {
			ahead.hash, ahead.hashErr = verifier.hashHeaderless(ctx, file)
			ahead.hashed = true
		}
	}
	return ahead
}

// needsSerial reports whether a file's check reads its disc's serial: a disc, or an image kept as
// one file, whose serial is not known yet.
func (verifier *Verifier) needsSerial(file *VerifiableFile) bool {
	return verifier.serials != nil && file.Serial == nil && (len(file.Tracks) > 0 || imageExtensions[strings.ToLower(path.Ext(file.Filename))])
}

// needsHeaderless reports whether a file's check hashes it without its header: a file of a
// platform with headers, not yet hashed so.
func (verifier *Verifier) needsHeaderless(file *VerifiableFile) bool {
	return romdomain.HasHeaderRules(file.Platform) && len(file.Tracks) == 0 && file.HeaderlessSHA1 == "" && verifier.storage != nil
}

// hashHeaderless hashes a stored file without its header.
func (verifier *Verifier) hashHeaderless(ctx context.Context, file *VerifiableFile) (romdomain.HeaderlessHash, error) {
	content, err := verifier.storage.Open(ctx, file.StoragePath)
	if err != nil {
		return romdomain.HeaderlessHash{}, fmt.Errorf("opening the file to hash it without its header: %w", err)
	}
	defer content.Close()
	return romdomain.HeaderlessDigest(file.Platform, io.Reader(content), content.Size)
}

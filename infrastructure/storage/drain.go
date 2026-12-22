package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// ErrCorruptCopy reports a copy whose content does not match its content address: the source
// is kept, and the copy dropped.
var ErrCorruptCopy = errors.New("storage: the copied file does not match its content address")

// Steps of a move, reported to the test hook after each one.
const (
	moveStepCopied   = "copied"
	moveStepRenamed  = "renamed"
	moveStepRecorded = "recorded"
)

// MoveKey moves the file under key from volume fromID to the volume new files go to now, and
// returns its size. The source is deleted only after the copy is flushed to disk, its SHA-256
// matches the key, and its new place is recorded, so a crash at any step leaves a readable copy
// (and at worst a second one, which the unreferenced-file sweep removes).
func (pool *Pool) MoveKey(ctx context.Context, key, fromID string) (int64, error) {
	pool.moving.Lock()
	defer pool.moving.Unlock()
	pool.mu.RLock()
	source, ok := pool.byID[fromID]
	pool.mu.RUnlock()
	if !ok {
		return 0, fmt.Errorf("storage: unknown volume %q", fromID)
	}
	if !source.health.Online {
		return 0, fault.StorageOffline(source.volume.Name)
	}
	if !isKey(key) {
		return 0, fmt.Errorf("storage: %q is not a storage key", key)
	}
	sourcePath := source.files.pathForKey(key)
	info, err := os.Stat(sourcePath)
	if err != nil {
		return 0, err
	}
	target, err := pool.choose(max(info.Size(), 1))
	if err != nil {
		return 0, err
	}
	if target == source {
		return 0, errors.New("storage: a draining volume cannot take files")
	}
	targetPath := target.files.pathForKey(key)
	if _, err := os.Stat(targetPath); err == nil {
		// Copied before, by a move that stopped short: check it rather than copy again.
		if err := verifyContent(targetPath, key); err != nil {
			if removeErr := os.Remove(targetPath); removeErr != nil {
				return 0, errors.Join(err, removeErr)
			}
			return 0, err
		}
	} else {
		if err := pool.copyInto(ctx, sourcePath, target, key); err != nil {
			pool.markFailed(ctx, target, err)
			return 0, err
		}
		if err := pool.step(moveStepRenamed); err != nil {
			return 0, err
		}
	}
	if pool.placements != nil {
		if err := pool.placements.PlaceObject(ctx, key, target.volume.ID, info.Size()); err != nil {
			return 0, err
		}
	}
	pool.changed(target.volume.ID)
	if err := pool.step(moveStepRecorded); err != nil {
		return 0, err
	}
	if err := os.Remove(sourcePath); err != nil && !errors.Is(err, os.ErrNotExist) {
		// The copy is recorded; the leftover is removed by the sweep as a second copy.
		pool.logger.WarnContext(ctx, "could not remove a moved file from its old volume", "volume", fromID, "error", err)
	}
	pool.changed(fromID)
	return info.Size(), nil
}

// step reports a finished step of a move to the test hook, which may stop the move there.
func (pool *Pool) step(name string) error {
	if pool.afterMoveStep == nil {
		return nil
	}
	return pool.afterMoveStep(name)
}

// copyInto copies the file at sourcePath into target under key, through a staged file that is
// flushed and checked against the key before it is renamed into place. Where the filesystem can,
// the copy shares the source's blocks instead, and is still checked. Large files are kept out of
// the page cache, which a drain would otherwise fill with files read once.
func (pool *Pool) copyInto(ctx context.Context, sourcePath string, target *member, key string) error {
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	staged, err := os.CreateTemp(target.root, stagedPrefix+"*"+stagedSuffix)
	if err != nil {
		return storageError("creating a copy", err)
	}
	stagedPath := staged.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(stagedPath)
		}
	}()
	digest := sha256.New()
	var copyErr error
	if cloneInto(staged, source) {
		readThrough(staged)
		copyErr = hashInBlocks(ctx, digest, staged)
	} else if copyErr = reserve(staged, info.Size(), false); copyErr == nil {
		readThrough(source)
		_, copyErr = copyInBlocks(ctx, staged, io.TeeReader(source, digest))
	}
	syncErr := error(nil)
	if copyErr == nil {
		syncErr = staged.Sync()
	}
	if info.Size() >= uncachedSize {
		dropFromCache(staged)
		dropFromCache(source)
	}
	if err := errors.Join(copyErr, syncErr, staged.Close()); err != nil {
		return storageError("copying a file", err)
	}
	if hex.EncodeToString(digest.Sum(nil)) != key[3:] {
		return ErrCorruptCopy
	}
	if err := pool.step(moveStepCopied); err != nil {
		return err
	}
	if err := target.files.moveInto(stagedPath, target.files.pathForKey(key)); err != nil {
		return err
	}
	keep = true
	return nil
}

// verifyContent checks that the file at path hashes to key.
func verifyContent(path, key string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	readThrough(file)
	defer dropFromCache(file)
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != key[3:] {
		return ErrCorruptCopy
	}
	return nil
}

// DrainProgress is how far draining a volume has got.
type DrainProgress = storagedomain.DrainProgress

// DrainFinished is called once when a drained volume has nothing left on it.
type DrainFinished func(ctx context.Context, volume storagedomain.Volume, moved int, bytes int64)

// Drainer moves the files of draining volumes onto the others, one at a time.
type Drainer struct {
	pool     *Pool
	finished DrainFinished
	wake     chan struct{}
	// changed, when set, is told each time a drain's progress changes.
	changed func()

	mu       sync.Mutex
	progress map[string]*DrainProgress
}

// NewDrainer drains pool's draining volumes.
func NewDrainer(pool *Pool, finished DrainFinished) *Drainer {
	return &Drainer{pool: pool, finished: finished, wake: make(chan struct{}, 1), progress: map[string]*DrainProgress{}}
}

// Wake starts a round now, such as after a volume was set to drain.
func (drainer *Drainer) Wake() {
	select {
	case drainer.wake <- struct{}{}:
	default:
	}
}

// Progress returns how far draining volumeID has got, if it is being drained.
func (drainer *Drainer) Progress(volumeID string) (DrainProgress, bool) {
	drainer.mu.Lock()
	defer drainer.mu.Unlock()
	progress, ok := drainer.progress[volumeID]
	if !ok {
		return DrainProgress{}, false
	}
	return *progress, true
}

// drainRetry is how long a paused or unfinished drain waits before trying again.
const drainRetry = time.Minute

// Run drains volumes until ctx ends, a round at a time: at once when woken, and otherwise every
// drainRetry.
func (drainer *Drainer) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-drainer.wake:
		}
		drainer.Round(ctx)
		timer.Reset(drainRetry)
	}
}

// Round drains every draining, online volume as far as it can.
func (drainer *Drainer) Round(ctx context.Context) {
	draining := map[string]bool{}
	for _, status := range drainer.pool.Volumes() {
		if status.Volume.State != storagedomain.StateDraining {
			continue
		}
		draining[status.Volume.ID] = true
		if !status.Health.Online {
			drainer.update(status.Volume.ID, func(progress *DrainProgress) {
				progress.Paused = "offline"
			})
			continue
		}
		drainer.drain(ctx, status.Volume)
	}
	// Forget volumes no longer draining, so draining one again starts afresh.
	drainer.mu.Lock()
	for id := range drainer.progress {
		if !draining[id] {
			delete(drainer.progress, id)
		}
	}
	drainer.mu.Unlock()
}

// OnChange calls changed each time a drain's progress changes, so open pages can show it.
func (drainer *Drainer) OnChange(changed func()) *Drainer {
	drainer.changed = changed
	return drainer
}

func (drainer *Drainer) update(volumeID string, change func(*DrainProgress)) {
	drainer.mu.Lock()
	progress, ok := drainer.progress[volumeID]
	if !ok {
		progress = &DrainProgress{}
		drainer.progress[volumeID] = progress
	}
	change(progress)
	progress.UpdatedAt = time.Now()
	drainer.mu.Unlock()
	if drainer.changed != nil {
		drainer.changed()
	}
}

type pendingMove struct {
	key  string
	size int64
}

func (drainer *Drainer) drain(ctx context.Context, volume storagedomain.Volume) {
	var left []pendingMove
	var leftBytes int64
	err := drainer.pool.WalkVolume(ctx, volume.ID, func(stored StoredKey) error {
		left = append(left, pendingMove{key: stored.Key, size: stored.Size})
		leftBytes += stored.Size
		return nil
	})
	if err != nil {
		drainer.update(volume.ID, func(progress *DrainProgress) { progress.Paused, progress.LastError = "error", err.Error() })
		return
	}
	alreadyDone := false
	drainer.update(volume.ID, func(progress *DrainProgress) {
		alreadyDone = progress.Done && len(left) == 0
		progress.Left, progress.LeftBytes, progress.Failed, progress.Paused = len(left), leftBytes, 0, ""
	})
	if alreadyDone {
		return
	}
	for _, next := range left {
		if ctx.Err() != nil {
			return
		}
		size, err := drainer.pool.MoveKey(ctx, next.key, volume.ID)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// Deleted meanwhile.
			drainer.update(volume.ID, func(progress *DrainProgress) {
				progress.Left--
				progress.LeftBytes -= next.size
			})
		case fault.IsCode(err, fault.CodeInsufficientStorage):
			drainer.update(volume.ID, func(progress *DrainProgress) { progress.Paused = "no_room" })
			return
		case fault.IsCode(err, fault.CodeStorageOffline):
			drainer.update(volume.ID, func(progress *DrainProgress) { progress.Paused = "offline" })
			return
		case err != nil:
			drainer.pool.logger.WarnContext(ctx, "could not move a file off a draining volume", "volume", volume.ID, "error", err)
			drainer.update(volume.ID, func(progress *DrainProgress) {
				progress.Failed++
				progress.LastError = err.Error()
			})
		default:
			drainer.update(volume.ID, func(progress *DrainProgress) {
				progress.Moved++
				progress.MovedBytes += size
				progress.Left--
				progress.LeftBytes -= next.size
			})
		}
	}
	var moved int
	var movedBytes int64
	finished := false
	drainer.update(volume.ID, func(progress *DrainProgress) {
		if progress.Failed == 0 && progress.Left <= 0 && !progress.Done {
			progress.Done, progress.Left, progress.LeftBytes = true, 0, 0
			finished = true
		}
		moved, movedBytes = progress.Moved, progress.MovedBytes
	})
	if finished && drainer.finished != nil {
		drainer.finished(ctx, volume, moved, movedBytes)
	}
}

// hashInBlocks reads content into digest in writeBufferSize reads, checking ctx between them.
func hashInBlocks(ctx context.Context, digest io.Writer, content io.Reader) error {
	buffer := make([]byte, writeBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		filled, err := fill(content, buffer)
		digest.Write(buffer[:filled])
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

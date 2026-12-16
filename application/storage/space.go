// Package storage watches the disk that holds the library.
package storage

import (
	"context"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

const (
	// SpaceCheckInterval is how often free space is checked.
	SpaceCheckInterval = 10 * time.Minute
	// lowSpaceRepeat is how long space must stay low before it is reported again.
	lowSpaceRepeat = 24 * time.Hour
)

// SpaceWatcher records storage.low_space when the room left for new files, across every
// storage volume taking them, falls below a threshold: once as it falls, then again only after
// it has recovered past 110% of the threshold, or after a day still below it.
type SpaceWatcher struct {
	threshold int64
	free      func() (int64, bool)
	events    audit.Recorder

	mu         sync.Mutex
	reportedAt time.Time
	low        bool
}

// NewSpaceWatcher watches free (which reports false when free space cannot be measured); a
// threshold of 0 or less never reports.
func NewSpaceWatcher(threshold int64, free func() (int64, bool), events audit.Recorder) *SpaceWatcher {
	return &SpaceWatcher{threshold: threshold, free: free, events: events}
}

// Check measures free space at now and reports it if it is low and not reported recently.
// It returns whether it reported.
func (watcher *SpaceWatcher) Check(ctx context.Context, now time.Time) bool {
	if watcher.threshold <= 0 || watcher.free == nil {
		return false
	}
	free, ok := watcher.free()
	if !ok {
		return false
	}
	watcher.mu.Lock()
	defer watcher.mu.Unlock()
	if free >= watcher.threshold {
		// Hovering just above the threshold does not count as recovering.
		if free > watcher.threshold+watcher.threshold/10 {
			watcher.low = false
		}
		return false
	}
	if watcher.low && now.Sub(watcher.reportedAt) < lowSpaceRepeat {
		return false
	}
	watcher.low, watcher.reportedAt = true, now
	audit.OrNop(watcher.events).Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageLowSpace, TargetType: auditdomain.TargetStorage,
		Details: map[string]any{"free_bytes": free, "threshold_bytes": watcher.threshold},
	})
	return true
}

// Run checks every SpaceCheckInterval until ctx ends.
func (watcher *SpaceWatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(SpaceCheckInterval)
	defer ticker.Stop()
	watcher.Check(ctx, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			watcher.Check(ctx, now)
		}
	}
}

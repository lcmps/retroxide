package storage

import (
	"context"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

type spaceEvents struct{ events []auditdomain.Event }

func (log *spaceEvents) Record(_ context.Context, event auditdomain.Event) {
	log.events = append(log.events, event)
}

func TestLowSpaceIsReportedOnceUntilItRecovers(t *testing.T) {
	free, measured := int64(100), true
	log := &spaceEvents{}
	watcher := NewSpaceWatcher(100, func() (int64, bool) { return free, measured }, log)
	start := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	steps := []struct {
		free   int64
		after  time.Duration
		report bool
	}{
		{100, 0, false},             // at the threshold is not below it
		{99, time.Minute, true},     // falls below: reported
		{50, 2 * time.Hour, false},  // still low, reported recently
		{105, 3 * time.Hour, false}, // just above: not recovered yet
		{90, 4 * time.Hour, false},  // so falling again is not news
		{150, 5 * time.Hour, false}, // recovered past 110%
		{80, 6 * time.Hour, true},   // falls again: reported
		{80, 6*time.Hour + 23*time.Hour, false},
		{80, 6*time.Hour + 24*time.Hour, true}, // a day still low: reported again
	}
	for index, step := range steps {
		free = step.free
		if got := watcher.Check(context.Background(), start.Add(step.after)); got != step.report {
			t.Fatalf("step %d (%d free): reported %v, want %v", index, step.free, got, step.report)
		}
	}
	if len(log.events) != 3 || log.events[0].Action != auditdomain.ActionStorageLowSpace || log.events[0].Details["free_bytes"] != int64(99) || log.events[0].Details["threshold_bytes"] != int64(100) {
		t.Fatalf("events = %+v", log.events)
	}
	measured = false
	free = 1
	if watcher.Check(context.Background(), start.Add(100*time.Hour)) {
		t.Error("reported a size it could not measure")
	}
	if NewSpaceWatcher(0, func() (int64, bool) { return 0, true }, log).Check(context.Background(), start) {
		t.Error("a zero threshold reported")
	}
}

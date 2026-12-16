package factory

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeBIOSList struct {
	changed bool
	err     error
}

func (list fakeBIOSList) Refresh(context.Context) (bool, error) { return list.changed, list.err }

type countingRechecker struct{ calls int }

func (rechecker *countingRechecker) RecheckUnrecognized(context.Context) (int, error) {
	rechecker.calls++
	return 1, nil
}

func TestRefreshBIOSListRechecksOnlyWhenTheListChanged(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, test := range []struct {
		name  string
		list  fakeBIOSList
		calls int
	}{
		{"changed", fakeBIOSList{changed: true}, 1},
		{"unchanged", fakeBIOSList{}, 0},
		{"failed", fakeBIOSList{err: errors.New("offline")}, 0},
	} {
		rechecker := &countingRechecker{}
		refreshBIOSList(test.list, rechecker)(context.Background(), logger)
		if rechecker.calls != test.calls {
			t.Errorf("%s: rechecked %d times, want %d", test.name, rechecker.calls, test.calls)
		}
	}
}

type countingOptimizer struct {
	calls int
	err   error
}

func (optimizer *countingOptimizer) Optimize(context.Context) error {
	optimizer.calls++
	return optimizer.err
}

func TestOptimizeDatabaseRunsAndSurvivesFailure(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, optimizer := range []*countingOptimizer{{}, {err: errors.New("locked")}} {
		optimizeDatabase(optimizer)(context.Background(), logger)
		if optimizer.calls != 1 {
			t.Fatalf("Optimize called %d times, want 1", optimizer.calls)
		}
	}
}

type countingBackfiller struct {
	calls int
	err   error
}

func (backfiller *countingBackfiller) BackfillThumbnails(context.Context) (int, error) {
	backfiller.calls++
	return 2, backfiller.err
}

func TestBackfillThumbnailsRunsAndSurvivesFailure(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, backfiller := range []*countingBackfiller{{}, {err: errors.New("disk")}} {
		backfillThumbnails(backfiller)(context.Background(), logger)
		if backfiller.calls != 1 {
			t.Fatalf("BackfillThumbnails called %d times, want 1", backfiller.calls)
		}
	}
}

type batchPruner struct {
	remaining int64
	calls     int
	err       error
	cutoff    time.Time
}

func (pruner *batchPruner) DeleteAuditEventsBefore(_ context.Context, cutoff time.Time, batch int) (int64, error) {
	pruner.calls++
	pruner.cutoff = cutoff
	if pruner.err != nil {
		return 0, pruner.err
	}
	deleted := min(pruner.remaining, int64(batch))
	pruner.remaining -= deleted
	return deleted, nil
}

func TestPruneAuditDeletesInBatchesUntilDone(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	pruner := &batchPruner{remaining: 2500}
	pruneAudit(pruner, 90)(context.Background(), logger)
	if pruner.remaining != 0 || pruner.calls != 3 {
		t.Fatalf("remaining %d after %d calls, want 0 after 3", pruner.remaining, pruner.calls)
	}
	if age := time.Since(pruner.cutoff); age < 89*24*time.Hour || age > 91*24*time.Hour {
		t.Fatalf("cutoff %v ago, want 90 days", age)
	}
}

func TestPruneAuditKeepsEverythingAtZeroAndSurvivesFailure(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	keep := &batchPruner{remaining: 10}
	pruneAudit(keep, 0)(context.Background(), logger)
	if keep.calls != 0 {
		t.Fatalf("retention 0 pruned %d times", keep.calls)
	}
	failing := &batchPruner{err: errors.New("locked")}
	pruneAudit(failing, 30)(context.Background(), logger)
	if failing.calls != 1 {
		t.Fatalf("failing prune called %d times, want 1", failing.calls)
	}
}

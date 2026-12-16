package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

var (
	adminRequester  = identity.Requester{UserID: "admin", Role: identity.RoleAdmin}
	userRequester   = identity.Requester{UserID: "user", Role: identity.RoleUser}
	clientRequester = identity.Requester{UserID: "client", Role: identity.RoleClient}
)

// fakeOverview is an OverviewStore whose answers the tests set.
type fakeOverview struct {
	queueJob         *jobsdomain.QueueJob
	cancelQueued     bool
	cancelCalls      int
	summary          jobsdomain.Summary
	compressionPages map[jobsdomain.State]jobsdomain.Page
	cleared          int64
	clearedIDs       [][]string
	retried          bool
}

func (store *fakeOverview) ListQueueItems(context.Context, jobsdomain.State, jobsdomain.KindFilter, time.Time, time.Duration, int, *string) (jobsdomain.Page, error) {
	return jobsdomain.Page{}, nil
}
func (store *fakeOverview) ListDeadLetterItems(context.Context, jobsdomain.KindFilter, int, *string) (jobsdomain.Page, error) {
	return jobsdomain.Page{}, nil
}
func (store *fakeOverview) ListCompressionItems(_ context.Context, state jobsdomain.State, _ int, _ *string) (jobsdomain.Page, error) {
	page := store.compressionPages[state]
	return jobsdomain.Page{Items: append([]jobsdomain.Item(nil), page.Items...)}, nil
}
func (store *fakeOverview) DescribeCompression(_ context.Context, id string, state jobsdomain.State) (jobsdomain.Item, error) {
	return jobsdomain.Item{ID: "cmp:" + id, Kind: jobsdomain.KindCompress, State: state, ROMTitle: "Running Game"}, nil
}
func (store *fakeOverview) CountJobs(context.Context, time.Time, time.Duration) (jobsdomain.Summary, error) {
	return store.summary, nil
}
func (store *fakeOverview) FindQueueJob(context.Context, string, time.Time, time.Duration) (*jobsdomain.QueueJob, error) {
	return store.queueJob, nil
}
func (store *fakeOverview) CancelQueuedJob(context.Context, string, time.Time, time.Duration) (bool, error) {
	store.cancelCalls++
	return store.cancelQueued, nil
}
func (store *fakeOverview) RetryDeadLetter(context.Context, string) (bool, error) {
	return store.retried, nil
}
func (store *fakeOverview) RetryDeadLetters(context.Context, jobsdomain.KindFilter, int) (int, error) {
	return 4, nil
}
func (store *fakeOverview) DeleteDeadLetters(context.Context, jobsdomain.KindFilter, []string) (int64, error) {
	return 2, nil
}
func (store *fakeOverview) ClearCompressionFailures(_ context.Context, ids []string) (int64, error) {
	store.clearedIDs = append(store.clearedIDs, ids)
	return store.cleared, nil
}

type fakeCompressions struct {
	running    string
	percent    int
	outcome    jobsdomain.CancelOutcome
	requestErr error
	requested  []string
}

func (compressions *fakeCompressions) Compressing() (string, int, bool) {
	return compressions.running, compressions.percent, compressions.running != ""
}
func (compressions *fakeCompressions) CancelCompression(context.Context, string) (jobsdomain.CancelOutcome, error) {
	return compressions.outcome, nil
}
func (compressions *fakeCompressions) RequestCompressionByID(_ context.Context, id string) error {
	compressions.requested = append(compressions.requested, id)
	return compressions.requestErr
}

type recordedEvents []auditdomain.Event

func (events *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	*events = append(*events, event)
}

func newTestAdmin() (*Admin, *fakeOverview, *fakeCompressions, *recordedEvents, *int) {
	store, compressions, events, woken := &fakeOverview{}, &fakeCompressions{}, &recordedEvents{}, new(int)
	admin := NewAdmin(store, compressions, func() { *woken++ }).WithAudit(events)
	return admin, store, compressions, events, woken
}

func TestNonAdminIsForbidden(t *testing.T) {
	admin, _, _, _, _ := newTestAdmin()
	ctx := context.Background()
	for _, requester := range []identity.Requester{userRequester, clientRequester, {}} {
		calls := map[string]error{}
		_, calls["summary"] = admin.Summary(ctx, requester)
		_, calls["list"] = admin.List(ctx, requester, jobsdomain.StateQueued, jobsdomain.KindScrape, 50, nil)
		calls["retry"] = admin.Retry(ctx, requester, "dl:1")
		_, calls["cancel"] = admin.Cancel(ctx, requester, "q:1")
		calls["dismiss"] = admin.Dismiss(ctx, requester, "dl:1")
		_, calls["retry all"] = admin.RetryFailed(ctx, requester, jobsdomain.KindScrape)
		_, calls["clear all"] = admin.ClearFailed(ctx, requester, jobsdomain.KindScrape)
		for name, err := range calls {
			if !fault.IsCode(err, fault.CodeForbidden) {
				t.Errorf("%v %s = %v, want forbidden", requester.Role, name, err)
			}
		}
	}
}

func TestCancelIdentifyIsRefused(t *testing.T) {
	admin, store, _, events, _ := newTestAdmin()
	store.queueJob = &jobsdomain.QueueJob{ID: "1", Kind: jobsdomain.KindIdentifyROM}
	store.cancelQueued = true
	if _, err := admin.Cancel(context.Background(), adminRequester, "q:1"); !fault.IsCode(err, fault.CodeNotCancellable) {
		t.Fatalf("cancelling an identify = %v, want not cancellable", err)
	}
	if store.cancelCalls != 0 || len(*events) != 0 {
		t.Errorf("deleted %d jobs and recorded %d events, want none", store.cancelCalls, len(*events))
	}
}

func TestCancelQueuedScrape(t *testing.T) {
	ctx := context.Background()
	admin, store, _, events, _ := newTestAdmin()
	store.queueJob = &jobsdomain.QueueJob{ID: "1", Kind: jobsdomain.KindScrapeROM, Running: true}
	if _, err := admin.Cancel(ctx, adminRequester, "q:1"); !fault.IsCode(err, fault.CodeNotCancellable) {
		t.Errorf("cancelling a running scrape = %v, want not cancellable", err)
	}
	store.queueJob.Running = false
	// A worker claims it between the look and the delete.
	if _, err := admin.Cancel(ctx, adminRequester, "q:1"); !fault.IsCode(err, fault.CodeNotCancellable) {
		t.Errorf("cancelling a scrape claimed meanwhile = %v, want not cancellable", err)
	}
	store.cancelQueued = true
	outcome, err := admin.Cancel(ctx, adminRequester, "q:1")
	if err != nil || outcome != jobsdomain.CancelCancelled {
		t.Fatalf("Cancel() = %q, %v", outcome, err)
	}
	if len(*events) != 1 || (*events)[0].Action != auditdomain.ActionJobCancelled || (*events)[0].TargetID != "q:1" || (*events)[0].Details["outcome"] != "cancelled" {
		t.Errorf("events = %+v", *events)
	}
	store.queueJob = nil
	if _, err := admin.Cancel(ctx, adminRequester, "q:2"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("cancelling a finished job = %v, want not found", err)
	}
	if _, err := admin.Cancel(ctx, adminRequester, "dl:2"); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("cancelling a failure = %v, want a validation error", err)
	}
}

func TestRetryFailedCompression(t *testing.T) {
	ctx := context.Background()
	admin, store, compressions, events, woken := newTestAdmin()
	store.cleared = 1
	if err := admin.Retry(ctx, adminRequester, "cmp:rf_a"); err != nil {
		t.Fatal(err)
	}
	if len(compressions.requested) != 1 || compressions.requested[0] != "rf_a" || *woken != 1 {
		t.Errorf("requested %v, woke %d times", compressions.requested, *woken)
	}
	if len(*events) != 1 || (*events)[0].Action != auditdomain.ActionJobRetried {
		t.Errorf("events = %+v", *events)
	}
	compressions.requestErr = fault.NotCompressible("already a CHD")
	if err := admin.Retry(ctx, adminRequester, "cmp:rf_b"); !fault.IsCode(err, fault.CodeNotCompressible) {
		t.Errorf("retrying a disc compressed since = %v, want not compressible", err)
	}
	store.cleared = 0
	if err := admin.Retry(ctx, adminRequester, "cmp:rf_c"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("retrying a disc that did not fail = %v, want not found", err)
	}
	if err := admin.Retry(ctx, adminRequester, "dl:7"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("retrying a failure retried already = %v, want not found", err)
	}
	if err := admin.Retry(ctx, adminRequester, "q:7"); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("retrying a queued job = %v, want a validation error", err)
	}
}

func TestRunningCompressionMovesFromQueued(t *testing.T) {
	ctx := context.Background()
	admin, store, compressions, _, _ := newTestAdmin()
	store.summary = jobsdomain.NewSummary()
	store.summary[jobsdomain.StateQueued][jobsdomain.KindCompress] = 3
	store.compressionPages = map[jobsdomain.State]jobsdomain.Page{jobsdomain.StateQueued: {Items: []jobsdomain.Item{
		{ID: "cmp:rf_a", Kind: jobsdomain.KindCompress}, {ID: "cmp:rf_b", Kind: jobsdomain.KindCompress},
	}}}
	compressions.running, compressions.percent = "rf_a", 40

	summary, err := admin.Summary(ctx, adminRequester)
	if err != nil {
		t.Fatal(err)
	}
	if summary["queued"]["compress"] != 2 || summary["running"]["compress"] != 1 || summary["failed"]["identify"] != 0 {
		t.Errorf("summary = %v", summary)
	}
	queued, err := admin.List(ctx, adminRequester, jobsdomain.StateQueued, jobsdomain.KindCompress, 50, nil)
	if err != nil || len(queued.Items) != 1 || queued.Items[0].ID != "cmp:rf_b" {
		t.Errorf("queued = %+v, %v", queued.Items, err)
	}
	running, err := admin.List(ctx, adminRequester, jobsdomain.StateRunning, jobsdomain.KindCompress, 50, nil)
	if err != nil || len(running.Items) != 1 || running.Items[0].Percent == nil || *running.Items[0].Percent != 40 || running.Items[0].ROMTitle != "Running Game" {
		t.Errorf("running = %+v, %v", running.Items, err)
	}
	compressions.running = ""
	if running, _ = admin.List(ctx, adminRequester, jobsdomain.StateRunning, jobsdomain.KindCompress, 50, nil); running.Items == nil || len(running.Items) != 0 {
		t.Errorf("running with nothing compressing = %#v, want an empty list", running.Items)
	}
}

func TestBulkActionsAreRecorded(t *testing.T) {
	ctx := context.Background()
	admin, _, _, events, _ := newTestAdmin()
	if count, err := admin.RetryFailed(ctx, adminRequester, jobsdomain.KindScrape); err != nil || count != 4 {
		t.Errorf("RetryFailed() = %d, %v", count, err)
	}
	if count, err := admin.ClearFailed(ctx, adminRequester, jobsdomain.KindIdentify); err != nil || count != 2 {
		t.Errorf("ClearFailed() = %d, %v", count, err)
	}
	if len(*events) != 2 || (*events)[0].Details["count"] != 4 || (*events)[1].Action != auditdomain.ActionJobCleared || (*events)[1].Details["kind"] != "identify" {
		t.Errorf("events = %+v", *events)
	}
}

func TestInvalidIDs(t *testing.T) {
	admin, _, _, _, _ := newTestAdmin()
	for _, id := range []string{"", "q", "q:", "q:abc", "q:0", "dl:-1", "x:1", "cmp:", "1"} {
		if err := admin.Retry(context.Background(), adminRequester, id); !fault.IsCode(err, fault.CodeValidation) {
			t.Errorf("Retry(%q) = %v, want a validation error", id, err)
		}
	}
}

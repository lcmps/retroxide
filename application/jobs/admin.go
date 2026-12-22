package jobs

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/live"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

// OverviewStore reads and changes the queue and the discs' compression flags for administrators.
type OverviewStore interface {
	ListQueueItems(ctx context.Context, state jobsdomain.State, filter jobsdomain.KindFilter, now time.Time, claimTimeout time.Duration, limit int, cursor *string) (jobsdomain.Page, error)
	ListDeadLetterItems(ctx context.Context, filter jobsdomain.KindFilter, limit int, cursor *string) (jobsdomain.Page, error)
	ListCompressionItems(ctx context.Context, state jobsdomain.State, limit int, cursor *string) (jobsdomain.Page, error)
	DescribeCompression(ctx context.Context, romFileID string, state jobsdomain.State) (jobsdomain.Item, error)
	CountJobs(ctx context.Context, now time.Time, claimTimeout time.Duration) (jobsdomain.Summary, error)
	FindQueueJob(ctx context.Context, id string, now time.Time, claimTimeout time.Duration) (*jobsdomain.QueueJob, error)
	CancelQueuedJob(ctx context.Context, id string, now time.Time, claimTimeout time.Duration) (bool, error)
	RetryDeadLetter(ctx context.Context, id string) (bool, error)
	RetryDeadLetters(ctx context.Context, filter jobsdomain.KindFilter, limit int) (int, error)
	DeleteDeadLetters(ctx context.Context, filter jobsdomain.KindFilter, ids []string) (int64, error)
	ClearCompressionFailures(ctx context.Context, ids []string) (int64, error)
}

// Compressions is the disc compressor, as the jobs page drives it.
type Compressions interface {
	// Compressing reports the disc being compressed and how far along it is, if any.
	Compressing() (romFileID string, percent int, ok bool)
	CancelCompression(ctx context.Context, romFileID string) (jobsdomain.CancelOutcome, error)
	RequestCompressionByID(ctx context.Context, romFileID string) error
}

// maxBulk bounds how many failures one "retry all" queues again.
const maxBulk = 5000

// Admin shows administrators the background work and lets them retry, cancel and clear it.
type Admin struct {
	store        OverviewStore
	compressions Compressions
	wake         func()
	events       audit.Recorder
	publisher    live.Publisher
	now          func() time.Time
}

// NewAdmin returns the jobs overview. wake starts the workers and the compressor after work is
// queued again; nil when nothing needs waking.
func NewAdmin(store OverviewStore, compressions Compressions, wake func()) *Admin {
	if wake == nil {
		wake = func() {}
	}
	return &Admin{store: store, compressions: compressions, wake: wake, events: audit.Nop, now: time.Now}
}

// WithAudit records retries, cancels and clears with recorder.
func (admin *Admin) WithAudit(recorder audit.Recorder) *Admin {
	admin.events = audit.OrNop(recorder)
	return admin
}

// WithLive tells publisher of each retry, cancel and clear, so other open jobs pages follow.
func (admin *Admin) WithLive(publisher live.Publisher) *Admin {
	admin.publisher = publisher
	return admin
}

// record notes a change an administrator made, for the audit log and the open jobs pages.
func (admin *Admin) record(ctx context.Context, requester identity.Requester, action, target string, details map[string]any) {
	if admin.publisher != nil {
		admin.publisher.Publish(live.TopicJobs)
	}
	admin.events.Record(ctx, audit.By(requester, auditdomain.Event{
		Action: action, TargetType: auditdomain.TargetJob, TargetID: target, Details: details,
	}))
}

func requireAdmin(requester identity.Requester) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	return nil
}

// ParseState reads a state named in a request.
func ParseState(value string) (jobsdomain.State, error) {
	for _, state := range jobsdomain.States {
		if string(state) == value {
			return state, nil
		}
	}
	return "", fault.Validation("state must be queued, running or failed")
}

// ParseKind reads a kind named in a request.
func ParseKind(value string) (jobsdomain.Kind, error) {
	for _, kind := range jobsdomain.Kinds {
		if string(kind) == value {
			return kind, nil
		}
	}
	return "", fault.Validation("kind must be identify, scrape, compress or other")
}

// itemID is a parsed item ID: its prefix (q, dl or cmp) and the ID in its source.
type itemID struct {
	source, id string
}

func parseItemID(value string) (itemID, error) {
	source, id, ok := strings.Cut(value, ":")
	invalid := fault.Validation("invalid job id")
	if !ok || id == "" || len(id) > 67 {
		return itemID{}, invalid
	}
	switch source {
	case "q", "dl":
		if number, err := strconv.ParseUint(id, 10, 64); err != nil || number == 0 {
			return itemID{}, invalid
		}
	case "cmp":
	default:
		return itemID{}, invalid
	}
	return itemID{source: source, id: id}, nil
}

// Summary counts the work in each state, by kind.
func (admin *Admin) Summary(ctx context.Context, requester identity.Requester) (SummaryDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return nil, err
	}
	summary, err := admin.store.CountJobs(ctx, admin.now(), ClaimTimeout)
	if err != nil {
		return nil, err
	}
	// The disc being compressed is still flagged, so it was counted as waiting.
	if _, _, running := admin.compressions.Compressing(); running {
		summary[jobsdomain.StateRunning][jobsdomain.KindCompress] = 1
		if summary[jobsdomain.StateQueued][jobsdomain.KindCompress] > 0 {
			summary[jobsdomain.StateQueued][jobsdomain.KindCompress]--
		}
	}
	return summaryDTO(summary), nil
}

// List returns a page of the work of kind in state.
func (admin *Admin) List(ctx context.Context, requester identity.Requester, state jobsdomain.State, kind jobsdomain.Kind, limit int, cursor *string) (PageDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return PageDTO{}, err
	}
	page, err := admin.list(ctx, state, kind, limit, cursor)
	if err != nil {
		return PageDTO{}, err
	}
	return pageDTO(page), nil
}

func (admin *Admin) list(ctx context.Context, state jobsdomain.State, kind jobsdomain.Kind, limit int, cursor *string) (jobsdomain.Page, error) {
	if kind != jobsdomain.KindCompress {
		filter := jobsdomain.QueueFilter(kind)
		if state == jobsdomain.StateFailed {
			return admin.store.ListDeadLetterItems(ctx, filter, limit, cursor)
		}
		return admin.store.ListQueueItems(ctx, state, filter, admin.now(), ClaimTimeout, limit, cursor)
	}
	runningID, percent, running := admin.compressions.Compressing()
	switch state {
	case jobsdomain.StateRunning:
		if !running || cursor != nil {
			return jobsdomain.Page{Items: []jobsdomain.Item{}}, nil
		}
		item, err := admin.store.DescribeCompression(ctx, runningID, jobsdomain.StateRunning)
		if err != nil {
			return jobsdomain.Page{}, err
		}
		item.Percent = &percent
		return jobsdomain.Page{Items: []jobsdomain.Item{item}}, nil
	case jobsdomain.StateQueued:
		page, err := admin.store.ListCompressionItems(ctx, state, limit, cursor)
		if err != nil || !running {
			return page, err
		}
		kept := page.Items[:0]
		for _, item := range page.Items {
			if item.ID != "cmp:"+runningID {
				kept = append(kept, item)
			}
		}
		page.Items = kept
		return page, nil
	default:
		return admin.store.ListCompressionItems(ctx, state, limit, cursor)
	}
}

// Retry queues a failed piece of work again.
func (admin *Admin) Retry(ctx context.Context, requester identity.Requester, id string) error {
	if err := requireAdmin(requester); err != nil {
		return err
	}
	parsed, err := parseItemID(id)
	if err != nil {
		return err
	}
	switch parsed.source {
	case "dl":
		retried, err := admin.store.RetryDeadLetter(ctx, parsed.id)
		if err != nil {
			return err
		}
		if !retried {
			return fault.NotFound()
		}
		admin.wake()
	case "cmp":
		if err := admin.retryCompression(ctx, parsed.id); err != nil {
			return err
		}
		admin.wake()
	default:
		return fault.Validation("only failed work can be retried")
	}
	admin.record(ctx, requester, auditdomain.ActionJobRetried, id, map[string]any{"count": 1})
	return nil
}

// retryCompression asks again for a disc whose compression failed. A disc that can no longer be
// compressed (it was compressed since, or deleted) loses its failure instead.
func (admin *Admin) retryCompression(ctx context.Context, romFileID string) error {
	cleared, err := admin.store.ClearCompressionFailures(ctx, []string{romFileID})
	if err != nil {
		return err
	}
	if cleared == 0 {
		return fault.NotFound()
	}
	if err := admin.compressions.RequestCompressionByID(ctx, romFileID); err != nil {
		// The file is gone, cannot be compressed any more, or this server cannot compress.
		if fault.IsCode(err, fault.CodeNotFound) || fault.IsCode(err, fault.CodeValidation) || fault.IsCode(err, fault.CodeNotCompressible) {
			return fault.NotCompressible("this file can no longer be compressed")
		}
		return err
	}
	return nil
}

// Cancel stops a piece of work that has not finished.
func (admin *Admin) Cancel(ctx context.Context, requester identity.Requester, id string) (jobsdomain.CancelOutcome, error) {
	if err := requireAdmin(requester); err != nil {
		return "", err
	}
	parsed, err := parseItemID(id)
	if err != nil {
		return "", err
	}
	var outcome jobsdomain.CancelOutcome
	var kind jobsdomain.Kind
	switch parsed.source {
	case "q":
		job, err := admin.store.FindQueueJob(ctx, parsed.id, admin.now(), ClaimTimeout)
		if err != nil {
			return "", err
		}
		if job == nil {
			return "", fault.NotFound()
		}
		kind = jobsdomain.KindOf(job.Kind)
		if !jobsdomain.Cancellable(job.Kind) {
			return "", fault.NotCancellable("identifying is part of the upload and cannot be cancelled")
		}
		if job.Running {
			return "", fault.NotCancellable("this job is already running and will finish shortly")
		}
		cancelled, err := admin.store.CancelQueuedJob(ctx, parsed.id, admin.now(), ClaimTimeout)
		if err != nil {
			return "", err
		}
		if !cancelled {
			// A worker claimed it between the look and the delete.
			return "", fault.NotCancellable("this job is already running and will finish shortly")
		}
		outcome = jobsdomain.CancelCancelled
	case "cmp":
		kind = jobsdomain.KindCompress
		if outcome, err = admin.compressions.CancelCompression(ctx, parsed.id); err != nil {
			return "", err
		}
	default:
		return "", fault.Validation("failed work can be dismissed, not cancelled")
	}
	admin.record(ctx, requester, auditdomain.ActionJobCancelled, id, map[string]any{"kind": string(kind), "outcome": string(outcome)})
	return outcome, nil
}

// Dismiss forgets one failure without retrying it.
func (admin *Admin) Dismiss(ctx context.Context, requester identity.Requester, id string) error {
	if err := requireAdmin(requester); err != nil {
		return err
	}
	parsed, err := parseItemID(id)
	if err != nil {
		return err
	}
	var removed int64
	switch parsed.source {
	case "dl":
		removed, err = admin.store.DeleteDeadLetters(ctx, jobsdomain.KindFilter{}, []string{parsed.id})
	case "cmp":
		removed, err = admin.store.ClearCompressionFailures(ctx, []string{parsed.id})
	default:
		return fault.Validation("only failed work can be dismissed")
	}
	if err != nil {
		return err
	}
	if removed == 0 {
		return fault.NotFound()
	}
	admin.record(ctx, requester, auditdomain.ActionJobCleared, id, map[string]any{"count": 1})
	return nil
}

// RetryFailed queues every failure of kind again, up to maxBulk, and returns how many.
func (admin *Admin) RetryFailed(ctx context.Context, requester identity.Requester, kind jobsdomain.Kind) (int, error) {
	if err := requireAdmin(requester); err != nil {
		return 0, err
	}
	var count int
	if kind == jobsdomain.KindCompress {
		ids, err := admin.failedCompressions(ctx)
		if err != nil {
			return 0, err
		}
		for _, id := range ids {
			switch err := admin.retryCompression(ctx, id); {
			case err == nil:
				count++
			case fault.IsCode(err, fault.CodeNotCompressible), fault.IsCode(err, fault.CodeNotFound):
				// It can no longer be compressed, and its failure is gone; nothing to retry.
			default:
				return count, err
			}
		}
		if count > 0 {
			admin.wake()
		}
	} else {
		filter := jobsdomain.QueueFilter(kind)
		var err error
		if count, err = admin.store.RetryDeadLetters(ctx, filter, maxBulk); err != nil {
			return count, err
		}
		if count > 0 {
			admin.wake()
		}
	}
	admin.record(ctx, requester, auditdomain.ActionJobRetried, string(kind), map[string]any{"kind": string(kind), "count": count})
	return count, nil
}

// failedCompressions returns the files whose compression failed, up to maxBulk.
func (admin *Admin) failedCompressions(ctx context.Context) ([]string, error) {
	var ids []string
	var cursor *string
	for len(ids) < maxBulk {
		page, err := admin.store.ListCompressionItems(ctx, jobsdomain.StateFailed, 100, cursor)
		if err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			ids = append(ids, strings.TrimPrefix(item.ID, "cmp:"))
		}
		if page.NextCursor == nil {
			break
		}
		cursor = page.NextCursor
	}
	return ids[:min(len(ids), maxBulk)], nil
}

// ClearFailed forgets every failure of kind, and returns how many.
func (admin *Admin) ClearFailed(ctx context.Context, requester identity.Requester, kind jobsdomain.Kind) (int, error) {
	if err := requireAdmin(requester); err != nil {
		return 0, err
	}
	var removed int64
	var err error
	if kind == jobsdomain.KindCompress {
		removed, err = admin.store.ClearCompressionFailures(ctx, nil)
	} else {
		filter := jobsdomain.QueueFilter(kind)
		removed, err = admin.store.DeleteDeadLetters(ctx, filter, nil)
	}
	if err != nil {
		return 0, err
	}
	admin.record(ctx, requester, auditdomain.ActionJobCleared, string(kind), map[string]any{"kind": string(kind), "count": removed})
	return int(removed), nil
}

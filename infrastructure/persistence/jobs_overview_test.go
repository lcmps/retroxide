package persistence

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestJobsOverview(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseJobsOverview(t, ctx, repositories, "jo")
}

const testClaimTimeout = 5 * time.Minute

type jobsFixture struct {
	identify, running, stale, other string // q: ids
	scrapeFailed, identifyFailed    string // dl: ids
	waitingFile, failedFile         string
}

// seedJobs stores work in every state, with names starting with prefix, as of now.
func seedJobs(t *testing.T, ctx context.Context, repositories *Repositories, prefix string, now time.Time) jobsFixture {
	t.Helper()
	db := repositories.DB.WithContext(ctx)
	owner := prefix + "-owner"
	if err := db.Create(&UserModel{ID: owner, Email: prefix + "@example.com", PasswordHash: "x", Role: "user"}).Error; err != nil {
		t.Fatal(err)
	}
	waiting := validROMFile(prefix+"-waiting", "waiting")
	waiting.Format = romdomain.FormatFile
	if _, err := repositories.UpsertROMFile(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	failed := validROMFile(prefix+"-failed", "failed")
	failed.Format = romdomain.FormatFile
	if _, err := repositories.UpsertROMFile(ctx, failed); err != nil {
		t.Fatal(err)
	}
	for _, rom := range []romdomain.ROM{
		{ID: prefix + "-rom", ROMFileID: waiting.ID, UploaderID: owner, Identity: romdomain.ROMIdentity{Title: "Waiting Game", Platform: "psx", IdentifiedBy: "test"}},
		// Two users' ROMs share the failed file; it is listed once, with the older ROM.
		{ID: prefix + "-shared-a", ROMFileID: failed.ID, UploaderID: owner, Identity: romdomain.ROMIdentity{Title: "Shared A", Platform: "ps2", IdentifiedBy: "test"}},
		{ID: prefix + "-shared-b", ROMFileID: failed.ID, UploaderID: "someone-else", Identity: romdomain.ROMIdentity{Title: "Shared B", Platform: "ps2", IdentifiedBy: "test"}},
	} {
		if err := repositories.SaveROM(ctx, rom); err != nil {
			t.Fatal(err)
		}
	}
	romID := prefix + "-rom"
	for _, upload := range []UploadModel{
		{ID: prefix + "-done", UploaderID: owner, OriginalFilename: "Waiting Game.iso", Status: "completed", ROMID: &romID},
		{ID: prefix + "-new", UploaderID: owner, OriginalFilename: "new.iso", Status: "processing"},
	} {
		if err := db.Create(&upload).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := repositories.SetCompressRequested(ctx, waiting.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCompressionFailed(ctx, failed.ID, "verification failed", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	claimedNow, claimedLongAgo := sqlTimestamp(now.Add(-time.Minute)), sqlTimestamp(now.Add(-time.Hour))
	queue := func(kind, upload string, claimed *string) string {
		model := JobQueueModel{Kind: kind, UploadID: upload, ROMFileID: waiting.ID, CreatedAt: sqlTimestamp(now), AvailableAt: sqlTimestamp(now), ClaimedAt: claimed}
		if err := db.Create(&model).Error; err != nil {
			t.Fatal(err)
		}
		return "q:" + formatID(model.ID)
	}
	dead := func(kind, upload, reason string) string {
		model := JobDeadLetterModel{Kind: kind, UploadID: upload, ROMFileID: waiting.ID, Attempt: 3, Reason: reason, DeadLetteredAt: sqlTimestamp(now)}
		if err := db.Create(&model).Error; err != nil {
			t.Fatal(err)
		}
		return "dl:" + formatID(model.ID)
	}
	return jobsFixture{
		identify:       queue(jobsdomain.KindIdentifyROM, prefix+"-new", nil),
		running:        queue(jobsdomain.KindScrapeROM, prefix+"-done", &claimedNow),
		stale:          queue(jobsdomain.KindScrapeROM, prefix+"-done", &claimedLongAgo),
		other:          queue("future_kind", prefix+"-done", nil),
		scrapeFailed:   dead(jobsdomain.KindScrapeROM, prefix+"-done", "scraper down"),
		identifyFailed: dead(jobsdomain.KindIdentifyROM, prefix+"-gone", "unreadable"),
		waitingFile:    waiting.ID,
		failedFile:     failed.ID,
	}
}

func formatID(id uint64) string {
	return strconv.FormatUint(id, 10)
}

func listIDs(page jobsdomain.Page) []string {
	ids := make([]string, len(page.Items))
	for index, item := range page.Items {
		ids[index] = item.ID
	}
	return ids
}

func exerciseJobsOverview(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	fixture := seedJobs(t, ctx, repositories, prefix, now)
	filter := func(kind jobsdomain.Kind) jobsdomain.KindFilter {
		value, _ := jobsdomain.QueueFilter(kind)
		return value
	}
	queue := func(state jobsdomain.State, kind jobsdomain.Kind) jobsdomain.Page {
		t.Helper()
		page, err := repositories.ListQueueItems(ctx, state, filter(kind), now, testClaimTimeout, 50, nil)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	// TestStaleClaimListsAsQueued: a claim older than the timeout belongs to a stopped worker.
	if got := listIDs(queue(jobsdomain.StateQueued, jobsdomain.KindScrape)); len(got) != 1 || got[0] != fixture.stale {
		t.Errorf("queued scrapes = %v, want the stale claim %s", got, fixture.stale)
	}
	running := queue(jobsdomain.StateRunning, jobsdomain.KindScrape)
	if got := listIDs(running); len(got) != 1 || got[0] != fixture.running {
		t.Fatalf("running scrapes = %v, want %s", got, fixture.running)
	}
	if item := running.Items[0]; item.ROMTitle != "Waiting Game" || item.Platform != "psx" || item.UploaderName != prefix+"@example.com" || item.Filename != "Waiting Game.iso" || item.EnqueuedAt == nil {
		t.Errorf("running scrape = %+v", item)
	}
	identify := queue(jobsdomain.StateQueued, jobsdomain.KindIdentify)
	if got := listIDs(identify); len(got) != 1 || got[0] != fixture.identify || identify.Items[0].ROMID != "" || identify.Items[0].Filename != "new.iso" {
		t.Errorf("queued identify = %+v", identify.Items)
	}
	if got := listIDs(queue(jobsdomain.StateQueued, jobsdomain.KindOther)); len(got) != 1 || got[0] != fixture.other {
		t.Errorf("queued other = %v, want %s", got, fixture.other)
	}

	// Pages follow on from each other.
	first, err := repositories.ListQueueItems(ctx, jobsdomain.StateQueued, jobsdomain.KindFilter{}, now, testClaimTimeout, 2, nil)
	if err != nil || len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %v, %v", listIDs(first), err)
	}
	second, err := repositories.ListQueueItems(ctx, jobsdomain.StateQueued, jobsdomain.KindFilter{}, now, testClaimTimeout, 2, first.NextCursor)
	if err != nil || len(second.Items) != 1 || second.NextCursor != nil {
		t.Fatalf("second page = %v, %v", listIDs(second), err)
	}

	failed, err := repositories.ListDeadLetterItems(ctx, filter(jobsdomain.KindScrape), 50, nil)
	if err != nil || len(failed.Items) != 1 {
		t.Fatalf("failed scrapes = %v, %v", listIDs(failed), err)
	}
	if item := failed.Items[0]; item.ID != fixture.scrapeFailed || item.Reason != "scraper down" || item.ROMTitle != "Waiting Game" || item.Attempt != 3 || item.FailedAt == nil {
		t.Errorf("failed scrape = %+v", item)
	}
	// A failed job whose upload is gone is still listed.
	if gone, err := repositories.ListDeadLetterItems(ctx, filter(jobsdomain.KindIdentify), 50, nil); err != nil || len(gone.Items) != 1 || gone.Items[0].Filename != "" {
		t.Errorf("failed identify = %+v, %v", gone.Items, err)
	}

	waiting, err := repositories.ListCompressionItems(ctx, jobsdomain.StateQueued, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !containsItem(waiting, "cmp:"+fixture.waitingFile, "Waiting Game") {
		t.Errorf("queued compressions = %+v", waiting.Items)
	}
	// TestCompressionItemListedOnceForSharedFile
	broken, err := repositories.ListCompressionItems(ctx, jobsdomain.StateFailed, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, item := range broken.Items {
		if item.ID == "cmp:"+fixture.failedFile {
			seen++
			if item.ROMID != prefix+"-shared-a" || item.Reason != "verification failed" || item.FailedAt == nil {
				t.Errorf("failed compression = %+v", item)
			}
		}
	}
	if seen != 1 {
		t.Errorf("the shared failed file is listed %d times, want once", seen)
	}

	summary, err := repositories.CountJobs(ctx, now, testClaimTimeout)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		state jobsdomain.State
		kind  jobsdomain.Kind
		count int
	}{
		{jobsdomain.StateQueued, jobsdomain.KindIdentify, 1}, {jobsdomain.StateQueued, jobsdomain.KindScrape, 1},
		{jobsdomain.StateQueued, jobsdomain.KindOther, 1}, {jobsdomain.StateRunning, jobsdomain.KindScrape, 1},
		{jobsdomain.StateFailed, jobsdomain.KindScrape, 1}, {jobsdomain.StateFailed, jobsdomain.KindIdentify, 1},
	} {
		if got := summary[want.state][want.kind]; got != want.count {
			t.Errorf("%s %s = %d, want %d", want.state, want.kind, got, want.count)
		}
	}
	if summary[jobsdomain.StateQueued][jobsdomain.KindCompress] < 1 || summary[jobsdomain.StateFailed][jobsdomain.KindCompress] < 1 {
		t.Errorf("compression counts = %v", summary)
	}

	// TestCancelQueuedRefusesClaimedJob: only a scrape no worker holds can be cancelled.
	for _, id := range []string{fixture.identify, fixture.running} {
		if cancelled, err := repositories.CancelQueuedJob(ctx, trimPrefix(id), now, testClaimTimeout); err != nil || cancelled {
			t.Errorf("cancelling %s = %v, %v; want refused", id, cancelled, err)
		}
	}
	if job, err := repositories.FindQueueJob(ctx, trimPrefix(fixture.running), now, testClaimTimeout); err != nil || job == nil || !job.Running {
		t.Errorf("running job = %+v, %v", job, err)
	}
	if cancelled, err := repositories.CancelQueuedJob(ctx, trimPrefix(fixture.stale), now, testClaimTimeout); err != nil || !cancelled {
		t.Errorf("cancelling the stale scrape = %v, %v", cancelled, err)
	}
	if job, err := repositories.FindQueueJob(ctx, trimPrefix(fixture.stale), now, testClaimTimeout); err != nil || job != nil {
		t.Errorf("cancelled job = %+v, %v; want gone", job, err)
	}

	// TestRetryAllIsIdempotent: two calls at once queue each failed job once.
	var group sync.WaitGroup
	counts := make([]int, 2)
	for index := range counts {
		group.Go(func() {
			count, err := repositories.RetryDeadLetters(ctx, filter(jobsdomain.KindScrape), 1000)
			if err != nil {
				t.Error(err)
			}
			counts[index] = count
		})
	}
	group.Wait()
	if counts[0]+counts[1] != 1 {
		t.Errorf("retried %v, want one job in all", counts)
	}
	if after := queue(jobsdomain.StateQueued, jobsdomain.KindScrape); len(after.Items) != 1 {
		t.Errorf("queued scrapes after retrying = %v, want the retried one", listIDs(after))
	} else if after.Items[0].EnqueuedAt == nil {
		t.Error("the retried job does not say when it was queued")
	}
	if removed, err := repositories.DeleteDeadLetters(ctx, filter(jobsdomain.KindIdentify), []string{trimPrefix(fixture.identifyFailed)}); err != nil || removed != 1 {
		t.Errorf("dismissing = %d, %v", removed, err)
	}
}

func containsItem(page jobsdomain.Page, id, title string) bool {
	for _, item := range page.Items {
		if item.ID == id && item.ROMTitle == title {
			return true
		}
	}
	return false
}

func trimPrefix(id string) string {
	_, rest, _ := strings.Cut(id, ":")
	return rest
}

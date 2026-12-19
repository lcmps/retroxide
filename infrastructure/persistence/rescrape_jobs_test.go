package persistence

import (
	"testing"
	"time"

	romapp "github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// A job about a ROM rather than an upload keeps the ROM through claiming, failing and retrying,
// and the jobs page names it from the ROM.
func TestRescrapeJobCarriesItsROM(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	rom, _ := seedDeleteROM(t, repositories, storage.New(t.TempDir()))
	rescrapes := jobsdomain.KindFilter{Kinds: []string{jobsdomain.KindRescrapeROM}}
	if err := repositories.Enqueue(ctx, jobsdomain.Payload{Kind: jobsdomain.KindRescrapeROM, ROMFileID: rom.ROMFileID, ROMID: rom.ID}); err != nil {
		t.Fatal(err)
	}
	queued, err := repositories.ListQueueItems(ctx, jobsdomain.StateQueued, rescrapes, time.Now(), testClaimTimeout, 50, nil)
	if err != nil || len(queued.Items) != 1 {
		t.Fatalf("queued rescrapes = %+v, %v", queued.Items, err)
	}
	if item := queued.Items[0]; item.ROMID != rom.ID || item.ROMTitle != "Game" || item.Platform != "nes" || item.UploaderID != "owner" || item.Kind != jobsdomain.KindScrape {
		t.Errorf("queued rescrape = %+v", item)
	}
	job, err := repositories.Claim(ctx, time.Now(), testClaimTimeout, rescrapes)
	if err != nil || job == nil || job.Payload.ROMID != rom.ID {
		t.Fatalf("claimed %+v, %v", job, err)
	}
	if err := repositories.DeadLetter(ctx, *job, 3, "scraper down"); err != nil {
		t.Fatal(err)
	}
	failed, err := repositories.ListDeadLetterItems(ctx, rescrapes, 50, nil)
	if err != nil || len(failed.Items) != 1 || failed.Items[0].ROMTitle != "Game" {
		t.Fatalf("failed rescrapes = %+v, %v", failed.Items, err)
	}
	if retried, err := repositories.RetryDeadLetters(ctx, rescrapes, 10); err != nil || retried != 1 {
		t.Fatalf("retried %d, %v", retried, err)
	}
	again, err := repositories.Claim(ctx, time.Now(), testClaimTimeout, rescrapes)
	if err != nil || again == nil || again.Payload.ROMID != rom.ID {
		t.Errorf("claimed after retry %+v, %v", again, err)
	}
}

func TestDeletingAROMRemovesItsRescrapeJobs(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	files := storage.New(t.TempDir())
	rom, _ := seedDeleteROM(t, repositories, files)
	other := "rom-other"
	for _, model := range []any{
		&JobQueueModel{Kind: jobsdomain.KindRescrapeROM, ROMFileID: rom.ROMFileID, ROMID: &rom.ID, AvailableAt: "2000-01-01 00:00:00"},
		&JobDeadLetterModel{Kind: jobsdomain.KindRescrapeROM, ROMFileID: rom.ROMFileID, ROMID: &rom.ID, Reason: "failed"},
		// Another ROM's job, on a file this deletion does not touch, stays.
		&JobQueueModel{Kind: jobsdomain.KindRescrapeROM, ROMFileID: "rf-other", ROMID: &other, AvailableAt: "2000-01-01 00:00:00"},
	} {
		if err := repositories.DB.Create(model).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := romapp.NewService(repositories, files, nil, nil).Delete(ctx, identity.Requester{UserID: "owner", Role: identity.RoleUser}, rom.ID); err != nil {
		t.Fatal(err)
	}
	assertDeleteCount(t, repositories, &JobQueueModel{}, 1)
	assertDeleteCount(t, repositories, &JobDeadLetterModel{}, 0)
}

func TestEnqueueRescrapeOncePerROM(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	for index, want := range []bool{true, false} {
		if queued, err := repositories.EnqueueRescrape(ctx, "rom-1", "rf-1"); err != nil || queued != want {
			t.Fatalf("request %d: queued %v, %v; want %v", index+1, queued, err, want)
		}
	}
	// Once it is running, asking again queues another, so changes since it started are fetched.
	if _, err := repositories.Claim(ctx, time.Now(), testClaimTimeout, jobsdomain.KindFilter{}); err != nil {
		t.Fatal(err)
	}
	if queued, err := repositories.EnqueueRescrape(ctx, "rom-1", "rf-1"); err != nil || !queued {
		t.Errorf("while running: queued %v, %v", queued, err)
	}
}

func TestDescribeJobSubject(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	rom, _ := seedDeleteROM(t, repositories, storage.New(t.TempDir()))
	for _, test := range []struct {
		payload     jobsdomain.Payload
		romID, name string
	}{
		{jobsdomain.Payload{ROMID: rom.ID}, rom.ID, "Game"},
		{jobsdomain.Payload{UploadID: "upload-1"}, rom.ID, "Game"},
		// Not identified yet: the file is all there is to name it by.
		{jobsdomain.Payload{UploadID: "upload-processing"}, "", "game.nes"},
		{jobsdomain.Payload{UploadID: "gone"}, "", ""},
		// Checking a stored file names only the file.
		{jobsdomain.Payload{ROMFileID: rom.ROMFileID}, rom.ID, "Game"},
		{jobsdomain.Payload{UploadID: "gone", ROMFileID: rom.ROMFileID}, rom.ID, "Game"},
	} {
		if romID, name := repositories.DescribeJobSubject(ctx, test.payload); romID != test.romID || name != test.name {
			t.Errorf("%+v: %q %q, want %q %q", test.payload, romID, name, test.romID, test.name)
		}
	}
}

// Checks of stored files carry neither an upload nor a ROM, and are listed by the ROM using the
// file, however many jobs are about the same one.
func TestChecksOfStoredFilesAreListedByTheirROM(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	rom, _ := seedDeleteROM(t, repositories, storage.New(t.TempDir()))
	if err := repositories.DB.Exec("DELETE FROM job_queue").Error; err != nil {
		t.Fatal(err)
	}
	check := jobsdomain.Payload{Kind: jobsdomain.KindVerifyROM, ROMFileID: rom.ROMFileID}
	for _, payload := range []jobsdomain.Payload{check, check, {Kind: jobsdomain.KindVerifyROM, ROMFileID: "rf-gone"}} {
		if err := repositories.Enqueue(ctx, payload); err != nil {
			t.Fatal(err)
		}
	}
	failed := JobDeadLetterModel{Kind: jobsdomain.KindVerifyROM, ROMFileID: rom.ROMFileID, Reason: "x", DeadLetteredAt: sqlTimestamp(time.Now())}
	if err := repositories.DB.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	queued, err := repositories.ListQueueItems(ctx, jobsdomain.StateQueued, jobsdomain.KindFilter{}, time.Now(), testClaimTimeout, 10, nil)
	if err != nil || len(queued.Items) != 3 {
		t.Fatalf("queued = %+v, %v", queued, err)
	}
	dead, err := repositories.ListDeadLetterItems(ctx, jobsdomain.KindFilter{Kinds: []string{jobsdomain.KindVerifyROM}}, 10, nil)
	if err != nil || len(dead.Items) != 1 {
		t.Fatalf("failed = %+v, %v", dead, err)
	}
	for index, item := range append(queued.Items, dead.Items...) {
		want := "Game"
		if index == 2 {
			want = ""
		}
		if item.ROMTitle != want || (item.ROMID == rom.ID) != (want != "") {
			t.Errorf("item %d = %+v, want title %q", index, item, want)
		}
	}
}

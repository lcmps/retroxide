package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

type eventLog struct{ events []auditdomain.Event }

func (log *eventLog) Record(_ context.Context, event auditdomain.Event) {
	log.events = append(log.events, event)
}

type namedSubjects struct{}

func (namedSubjects) DescribeJobSubject(_ context.Context, payload jobsdomain.Payload) (string, string) {
	if payload.UploadID == "upl-1" {
		return "rom-1", "Chrono Trigger"
	}
	return "", ""
}

type failingScraper struct{}

func (failingScraper) ScrapeUpload(context.Context, string) error { return errors.New("scraper down") }

// The hook hears of a job only once it is given up on, not on the attempts that are retried.
func TestDeadLetteredJobsAreRecordedAsFailed(t *testing.T) {
	log := &eventLog{}
	record := RecordFailures(log, namedSubjects{})
	queue := &workerTestQueue{}
	handlers := ROMPipeline(recordingIdentifier{identified: make(chan string, 1)}, &recordingEnqueuer{}, failingScraper{})
	job := jobsdomain.Job{ID: "job-1", Payload: jobsdomain.Payload{Kind: jobsdomain.KindScrapeROM, UploadID: "upl-1", ROMFileID: "rf-1"}}
	for attempt := range uint8(3) {
		job.Payload.Attempt = attempt
		processJob(context.Background(), queue, handlers, job, record)
		if attempt < 2 && len(log.events) != 0 {
			t.Fatalf("recorded a failure on attempt %d", attempt+1)
		}
	}
	if len(log.events) != 1 {
		t.Fatalf("%d events, want 1", len(log.events))
	}
	event := log.events[0]
	if event.Action != auditdomain.ActionJobFailed || event.ActorKind != auditdomain.ActorSystem || event.TargetType != auditdomain.TargetROM ||
		event.TargetID != "rom-1" || event.TargetName != "Chrono Trigger" || event.Details["kind"] != "scrape" ||
		event.Details["reason"] != "scraper down" || event.Details["attempts"] != uint8(3) {
		t.Fatalf("event = %+v", event)
	}

	// A job of a kind nothing handles is given up on at once; its upload names it.
	unknown := jobsdomain.Job{ID: "job-2", Payload: jobsdomain.Payload{Kind: "mystery", UploadID: "upl-2", ROMFileID: "rf-2"}}
	processJob(context.Background(), queue, handlers, unknown, record)
	if len(log.events) != 2 || log.events[1].TargetType != auditdomain.TargetUpload || log.events[1].TargetID != "upl-2" {
		t.Fatalf("unknown kind event = %+v", log.events[1:])
	}
}

func TestFailureReasonsAreCut(t *testing.T) {
	log := &eventLog{}
	RecordFailures(log, nil)(context.Background(), jobsdomain.Job{Payload: jobsdomain.Payload{Kind: jobsdomain.KindIdentifyROM, UploadID: "u"}}, 3, strings.Repeat("é", 400))
	if reason := log.events[0].Details["reason"].(string); len(reason) > maxFailureReasonBytes || !strings.HasPrefix(reason, "é") || strings.ContainsRune(reason, '�') {
		t.Errorf("reason = %d bytes", len(reason))
	}
}

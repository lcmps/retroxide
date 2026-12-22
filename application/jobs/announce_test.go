package jobs

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/live"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

type recordingPublisher struct{ calls [][]string }

func (publisher *recordingPublisher) Publish(topics ...string) {
	publisher.calls = append(publisher.calls, topics)
}

func TestAnnouncingQueueNamesWhatEachJobIsAbout(t *testing.T) {
	inner := &workerTestQueue{job: &jobsdomain.Job{ID: "7", Payload: jobsdomain.Payload{Kind: jobsdomain.KindRepairCHD, ROMID: "rom_1", ROMFileID: "rf_1", UploadID: "upl_1"}}}
	publisher := &recordingPublisher{}
	queue := NewAnnouncingQueue(NewNotifyingQueue(inner), publisher)
	ctx := context.Background()

	job, err := queue.Claim(ctx, time.Now(), time.Minute, jobsdomain.KindFilter{})
	if err != nil || job == nil {
		t.Fatalf("claim = %v, %v", job, err)
	}
	_ = queue.Complete(ctx, job.ID)
	_ = queue.Enqueue(ctx, jobsdomain.Payload{Kind: jobsdomain.KindScrapeROM})
	queue.Notify()

	about := []string{live.TopicJobs, live.ROM("rom_1"), live.File("rf_1"), live.Upload("upl_1")}
	finished := []string{live.TopicJobs, live.TopicROMs, live.ROM("rom_1"), live.File("rf_1"), live.Upload("upl_1")}
	want := [][]string{about, finished, {live.TopicJobs}, {live.TopicJobs}}
	if !slices.EqualFunc(publisher.calls, want, slices.Equal) {
		t.Fatalf("published %v, want %v", publisher.calls, want)
	}
	if len(queue.claimed) != 0 {
		t.Fatalf("finished jobs kept: %v", queue.claimed)
	}
}

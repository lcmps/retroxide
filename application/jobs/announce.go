package jobs

import (
	"context"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/live"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

// AnnouncingQueue tells open pages when a job is queued, starts, finishes, is retried or is
// given up on: the jobs page, and the ROM, ROM file and upload the job is about. A job that
// finishes may also have changed the library: added a ROM, named it or checked it.
type AnnouncingQueue struct {
	*NotifyingQueue
	publisher live.Publisher

	mu sync.Mutex
	// claimed keeps what each job running here is about, since finishing names only its id.
	claimed map[string]jobsdomain.Payload
}

func NewAnnouncingQueue(queue *NotifyingQueue, publisher live.Publisher) *AnnouncingQueue {
	return &AnnouncingQueue{NotifyingQueue: queue, publisher: publisher, claimed: map[string]jobsdomain.Payload{}}
}

func (queue *AnnouncingQueue) announce(payload jobsdomain.Payload, extra ...string) {
	if queue.publisher == nil {
		return
	}
	topics := append([]string{live.TopicJobs}, extra...)
	if payload.ROMID != "" {
		topics = append(topics, live.ROM(payload.ROMID))
	}
	if payload.ROMFileID != "" {
		topics = append(topics, live.File(payload.ROMFileID))
	}
	if payload.UploadID != "" {
		topics = append(topics, live.Upload(payload.UploadID))
	}
	queue.publisher.Publish(topics...)
}

// finished forgets the claimed job and announces it, with extra topics.
func (queue *AnnouncingQueue) finished(jobID string, extra ...string) {
	queue.mu.Lock()
	payload := queue.claimed[jobID]
	delete(queue.claimed, jobID)
	queue.mu.Unlock()
	queue.announce(payload, extra...)
}

// Notify wakes the workers for jobs enqueued within a transaction, and announces them.
func (queue *AnnouncingQueue) Notify() {
	queue.NotifyingQueue.Notify()
	queue.announce(jobsdomain.Payload{})
}

func (queue *AnnouncingQueue) Enqueue(ctx context.Context, payload jobsdomain.Payload) error {
	err := queue.NotifyingQueue.Enqueue(ctx, payload)
	if err == nil {
		queue.announce(payload)
	}
	return err
}

func (queue *AnnouncingQueue) Claim(ctx context.Context, now time.Time, claimTimeout time.Duration, filter jobsdomain.KindFilter) (*jobsdomain.Job, error) {
	job, err := queue.NotifyingQueue.Claim(ctx, now, claimTimeout, filter)
	if job != nil {
		queue.mu.Lock()
		queue.claimed[job.ID] = job.Payload
		queue.mu.Unlock()
		queue.announce(job.Payload)
	}
	return job, err
}

func (queue *AnnouncingQueue) Complete(ctx context.Context, jobID string) error {
	err := queue.NotifyingQueue.Complete(ctx, jobID)
	queue.finished(jobID, live.TopicROMs)
	return err
}

func (queue *AnnouncingQueue) Reschedule(ctx context.Context, jobID string, attempt uint8, at time.Time) error {
	err := queue.NotifyingQueue.Reschedule(ctx, jobID, attempt, at)
	queue.finished(jobID)
	return err
}

func (queue *AnnouncingQueue) DeadLetter(ctx context.Context, job jobsdomain.Job, attempt uint8, reason string) error {
	err := queue.NotifyingQueue.DeadLetter(ctx, job, attempt, reason)
	queue.announce(job.Payload, live.TopicROMs)
	return err
}

func (queue *AnnouncingQueue) RetryDeadLetter(ctx context.Context, deadLetterID string) (bool, error) {
	retried, err := queue.NotifyingQueue.RetryDeadLetter(ctx, deadLetterID)
	if retried {
		queue.announce(jobsdomain.Payload{})
	}
	return retried, err
}

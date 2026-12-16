package jobs

import (
	"context"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
)

// maxFailureReasonBytes caps the reason a job.failed event carries.
const maxFailureReasonBytes = 300

// JobSubjects names what a job was about, for its events.
type JobSubjects interface {
	// DescribeJobSubject returns the ROM a job's payload is about, if any, and a name for it
	// (the ROM's title, or the upload's filename); empty when they are gone.
	DescribeJobSubject(ctx context.Context, payload jobsdomain.Payload) (romID, name string)
}

// RecordFailures returns a Pool.OnDeadLetter that records each job given up on as job.failed.
func RecordFailures(recorder audit.Recorder, subjects JobSubjects) func(context.Context, jobsdomain.Job, uint8, string) {
	return func(ctx context.Context, job jobsdomain.Job, attempts uint8, reason string) {
		var romID, name string
		if subjects != nil {
			romID, name = subjects.DescribeJobSubject(ctx, job.Payload)
		}
		details := map[string]any{
			"kind": string(jobsdomain.KindOf(job.Payload.Kind)), "queue_kind": job.Payload.Kind,
			"attempts": attempts, "reason": truncateUTF8(reason, maxFailureReasonBytes),
		}
		if job.Payload.UploadID != "" {
			details["upload_id"] = job.Payload.UploadID
		}
		targetType, targetID := auditdomain.TargetUpload, job.Payload.UploadID
		if romID != "" {
			targetType, targetID = auditdomain.TargetROM, romID
		}
		audit.OrNop(recorder).Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionJobFailed,
			TargetType: targetType, TargetID: targetID, TargetName: name, Details: details,
		})
	}
}

func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

package storage

import (
	"context"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// RecordHealth returns a function recording a volume going offline or coming back, as the
// system.
func RecordHealth(events audit.Recorder) func(context.Context, storagedomain.Volume, storagedomain.Health) {
	return func(ctx context.Context, volume storagedomain.Volume, health storagedomain.Health) {
		action, details := auditdomain.ActionStorageVolumeOnline, map[string]any{"name": volume.Name}
		if !health.Online {
			action, details["reason"] = auditdomain.ActionStorageVolumeOffline, health.Reason
		}
		audit.OrNop(events).Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorSystem, Action: action, TargetType: auditdomain.TargetStorage,
			TargetID: volume.ID, TargetName: volume.Name, Details: details,
		})
	}
}

// RecordDrainFinished returns a function recording that a drained volume has nothing left on
// it, as the system.
func RecordDrainFinished(events audit.Recorder) func(context.Context, storagedomain.Volume, int, int64) {
	return func(ctx context.Context, volume storagedomain.Volume, moved int, bytes int64) {
		audit.OrNop(events).Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageDrainFinished, TargetType: auditdomain.TargetStorage,
			TargetID: volume.ID, TargetName: volume.Name, Details: map[string]any{"name": volume.Name, "files": moved, "bytes": bytes},
		})
	}
}

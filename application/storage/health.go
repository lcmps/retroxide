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

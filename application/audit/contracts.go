// Package audit records actions and reads them back for administrators.
package audit

import (
	"context"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	authdomain "github.com/lcmps/retroxide/domain/auth"
)

// Recorder records an action. It never fails the caller: a recorder that cannot record logs
// the problem and returns.
type Recorder interface {
	Record(ctx context.Context, event auditdomain.Event)
}

// Store keeps events.
type Store interface {
	AppendAuditEvent(ctx context.Context, event auditdomain.Event) error
	ListAuditEvents(ctx context.Context, filter auditdomain.Filter, limit int, cursor *string) (auditdomain.Page, error)
	DeleteAuditEventsBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error)
}

// Users looks up the account behind an actor, to name it.
type Users interface {
	FindByID(ctx context.Context, id string) (*authdomain.User, error)
}

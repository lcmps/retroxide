package audit

import (
	"context"
	"log/slog"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

// storeTimeout bounds how long recording an event may hold up the action that caused it.
const storeTimeout = 2 * time.Second

type nopRecorder struct{}

func (nopRecorder) Record(context.Context, auditdomain.Event) {}

// Nop records nothing.
var Nop Recorder = nopRecorder{}

// OrNop returns recorder, or Nop when it is nil.
func OrNop(recorder Recorder) Recorder {
	if recorder == nil {
		return Nop
	}
	return recorder
}

type fanout struct {
	recorders []Recorder
	users     Users
	logger    *slog.Logger
	now       func() time.Time
}

// Fanout returns a recorder that completes each event once and passes it to every recorder.
// It fills in the time, the origin and actor the context carries, and the actor's name, then
// normalizes the event. A recorder that panics is logged and skipped. users may be nil, in
// which case actors are recorded without a name unless the event names them.
func Fanout(logger *slog.Logger, users Users, recorders ...Recorder) Recorder {
	if logger == nil {
		logger = slog.Default()
	}
	return &fanout{recorders: recorders, users: users, logger: logger, now: time.Now}
}

func (fan *fanout) Record(ctx context.Context, event auditdomain.Event) {
	event = fan.complete(ctx, event).Normalized()
	for _, recorder := range fan.recorders {
		fan.recordOne(ctx, recorder, event)
	}
}

func (fan *fanout) recordOne(ctx context.Context, recorder Recorder, event auditdomain.Event) {
	defer func() {
		if recovered := recover(); recovered != nil {
			fan.logger.ErrorContext(ctx, "audit recorder panicked", "action", event.Action, "panic", recovered)
		}
	}()
	recorder.Record(ctx, event)
}

func (fan *fanout) complete(ctx context.Context, event auditdomain.Event) auditdomain.Event {
	if event.At.IsZero() {
		event.At = fan.now()
	}
	event.At = event.At.UTC()
	origin := OriginFrom(ctx)
	if event.IP == "" {
		event.IP = origin.IP
	}
	if event.RequestID == "" {
		event.RequestID = origin.RequestID
	}
	if event.ActorKind == "" {
		if actor, ok := ActorFrom(ctx); ok {
			event.ActorKind, event.ActorID, event.ActorName = actor.Kind, actor.ID, actor.Name
		} else {
			event.ActorKind = auditdomain.ActorSystem
		}
	}
	if event.ActorName == "" && event.ActorID != "" && fan.users != nil &&
		(event.ActorKind == auditdomain.ActorUser || event.ActorKind == auditdomain.ActorClient) {
		event.ActorName = fan.userEmail(ctx, event.ActorID)
	}
	return event
}

func (fan *fanout) userEmail(ctx context.Context, userID string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	user, err := fan.users.FindByID(ctx, userID)
	if err != nil || user == nil {
		return ""
	}
	return user.Email
}

type storeRecorder struct {
	store  Store
	logger *slog.Logger
}

// NewStoreRecorder returns a recorder that keeps events in store. A failure to store is logged
// as a warning and otherwise ignored, so the action that caused the event still succeeds; the
// event is stored even when the request that caused it was cancelled.
func NewStoreRecorder(store Store, logger *slog.Logger) Recorder {
	if logger == nil {
		logger = slog.Default()
	}
	return &storeRecorder{store: store, logger: logger}
}

func (recorder *storeRecorder) Record(ctx context.Context, event auditdomain.Event) {
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := recorder.store.AppendAuditEvent(storeCtx, event); err != nil {
		recorder.logger.WarnContext(ctx, "could not record audit event", "action", event.Action, "error", err)
	}
}

package audit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	authdomain "github.com/lcmps/retroxide/domain/auth"
	"github.com/lcmps/retroxide/domain/identity"
)

type memoryStore struct {
	mu     sync.Mutex
	events []auditdomain.Event
	err    error
	ctxErr error
}

func (store *memoryStore) AppendAuditEvent(ctx context.Context, event auditdomain.Event) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.ctxErr = ctx.Err()
	if store.err != nil {
		return store.err
	}
	event.ID = uint64(len(store.events) + 1)
	store.events = append(store.events, event)
	return nil
}

// ListAuditEvents pages the stored events newest first; the cursor is an index.
func (store *memoryStore) ListAuditEvents(_ context.Context, _ auditdomain.Filter, limit int, cursor *string) (auditdomain.Page, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	start := 0
	if cursor != nil {
		fmt.Sscan(*cursor, &start)
	}
	var page auditdomain.Page
	for index := start; index < len(store.events); index++ {
		if len(page.Items) == limit {
			next := fmt.Sprint(index)
			page.NextCursor = &next
			break
		}
		page.Items = append(page.Items, store.events[len(store.events)-1-index])
	}
	return page, nil
}

func (store *memoryStore) DeleteAuditEventsBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

type recorderFunc func(context.Context, auditdomain.Event)

func (record recorderFunc) Record(ctx context.Context, event auditdomain.Event) { record(ctx, event) }

type usersByID map[string]string

func (users usersByID) FindByID(_ context.Context, id string) (*authdomain.User, error) {
	email, ok := users[id]
	if !ok {
		return nil, nil
	}
	return &authdomain.User{ID: id, Email: email}, nil
}

func TestFanoutSwallowsStoreErrors(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	store := &memoryStore{err: errors.New("database is down")}
	recorder := Fanout(logger, nil, NewStoreRecorder(store, logger))

	recorder.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionROMDeleted})

	if !strings.Contains(logs.String(), "could not record audit event") || !strings.Contains(logs.String(), "rom.deleted") {
		t.Fatalf("log = %q", logs.String())
	}
}

func TestFanoutSurvivesAPanickingRecorder(t *testing.T) {
	var logs bytes.Buffer
	store := &memoryStore{}
	recorder := Fanout(slog.New(slog.NewTextHandler(&logs, nil)), nil,
		recorderFunc(func(context.Context, auditdomain.Event) { panic("boom") }),
		NewStoreRecorder(store, nil))

	recorder.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionLogin})

	if len(store.events) != 1 || !strings.Contains(logs.String(), "panicked") {
		t.Fatalf("events %d, log %q", len(store.events), logs.String())
	}
}

func TestStoreRecorderOutlivesTheRequest(t *testing.T) {
	store := &memoryStore{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	NewStoreRecorder(store, nil).Record(ctx, auditdomain.Event{Action: auditdomain.ActionLogout})
	if len(store.events) != 1 || store.ctxErr != nil {
		t.Fatalf("events %d, store saw context error %v", len(store.events), store.ctxErr)
	}
}

func TestFanoutCompletesEventsFromTheContext(t *testing.T) {
	store := &memoryStore{}
	recorder := Fanout(nil, usersByID{"u1": "alice@example.com"}, NewStoreRecorder(store, nil))
	ctx := WithOrigin(context.Background(), Origin{IP: "192.0.2.7", RequestID: "req-9"})
	ctx = WithRequester(ctx, identity.Requester{UserID: "u1", Role: identity.RoleUser})

	recorder.Record(ctx, auditdomain.Event{Action: auditdomain.ActionUploadAccepted, TargetName: strings.Repeat("x", 300)})

	got := store.events[0]
	if got.ActorKind != auditdomain.ActorUser || got.ActorID != "u1" || got.ActorName != "alice@example.com" ||
		got.IP != "192.0.2.7" || got.RequestID != "req-9" || got.At.IsZero() || got.At.Location() != time.UTC ||
		len(got.TargetName) != auditdomain.MaxTextLength {
		t.Fatalf("event = %+v", got)
	}
}

func TestFanoutKeepsAnExplicitActor(t *testing.T) {
	store := &memoryStore{}
	recorder := Fanout(nil, usersByID{"u1": "alice@example.com"}, NewStoreRecorder(store, nil))
	ctx := WithRequester(context.Background(), identity.Requester{UserID: "u1", Role: identity.RoleUser})

	recorder.Record(ctx, auditdomain.Event{ActorKind: auditdomain.ActorAnonymous, Action: auditdomain.ActionLoginFailed})
	recorder.Record(context.Background(), auditdomain.Event{Action: "test.background"})

	if store.events[0].ActorKind != auditdomain.ActorAnonymous || store.events[0].ActorID != "" {
		t.Fatalf("explicit actor replaced: %+v", store.events[0])
	}
	if store.events[1].ActorKind != auditdomain.ActorSystem {
		t.Fatalf("background event actor = %q, want system", store.events[1].ActorKind)
	}
}

func TestActorOf(t *testing.T) {
	for name, test := range map[string]struct {
		requester identity.Requester
		want      Actor
	}{
		"admin":  {identity.Requester{UserID: "a", Role: identity.RoleAdmin}, Actor{Kind: auditdomain.ActorUser, ID: "a"}},
		"user":   {identity.Requester{UserID: "u", Role: identity.RoleUser}, Actor{Kind: auditdomain.ActorUser, ID: "u"}},
		"client": {identity.Requester{UserID: "a", Role: identity.RoleClient}, Actor{Kind: auditdomain.ActorClient, ID: "a"}},
		"system": {identity.Requester{}, Actor{Kind: auditdomain.ActorSystem}},
	} {
		if got := ActorOf(test.requester); got != test.want {
			t.Errorf("%s: %+v, want %+v", name, got, test.want)
		}
	}
}

func TestReadingRequiresAnAdministrator(t *testing.T) {
	service := NewService(&memoryStore{})
	for _, requester := range []identity.Requester{
		{UserID: "u", Role: identity.RoleUser},
		{UserID: "a", Role: identity.RoleClient},
		{},
	} {
		if _, err := service.List(context.Background(), requester, auditdomain.Filter{}, 10, nil); !fault.IsCode(err, fault.CodeForbidden) {
			t.Errorf("List as %+v = %v, want forbidden", requester, err)
		}
		err := service.Export(context.Background(), requester, auditdomain.Filter{}, func(EventDTO) error { return nil })
		if !fault.IsCode(err, fault.CodeForbidden) {
			t.Errorf("Export as %+v = %v, want forbidden", requester, err)
		}
	}
}

func TestExportPagesAndStopsAtTheCap(t *testing.T) {
	store := &memoryStore{}
	for range MaxExportEvents + 5 {
		store.events = append(store.events, auditdomain.Event{Action: auditdomain.ActionLogin})
	}
	admin := identity.Requester{UserID: "a", Role: identity.RoleAdmin}
	written := 0
	if err := NewService(store).Export(context.Background(), admin, auditdomain.Filter{}, func(EventDTO) error { written++; return nil }); err != nil {
		t.Fatal(err)
	}
	if written != MaxExportEvents {
		t.Fatalf("exported %d events, want %d", written, MaxExportEvents)
	}
}

func TestListPresentsEvents(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	store := &memoryStore{events: []auditdomain.Event{{ID: 7, At: at, ActorKind: auditdomain.ActorUser, Action: auditdomain.ActionLogin, Details: map[string]any{"remember": true}}}}
	page, err := NewService(store).List(context.Background(), identity.Requester{UserID: "a", Role: identity.RoleAdmin}, auditdomain.Filter{}, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].At != "2026-12-15T09:00:00Z" || page.Items[0].ID != 7 || page.Items[0].Details["remember"] != true {
		t.Fatalf("page = %+v", page)
	}
}

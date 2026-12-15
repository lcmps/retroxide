package persistence

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

func appendEvent(t *testing.T, repositories *Repositories, ctx context.Context, event auditdomain.Event) {
	t.Helper()
	if event.At.IsZero() {
		event.At = time.Now()
	}
	if event.ActorKind == "" {
		event.ActorKind = auditdomain.ActorUser
	}
	if err := repositories.AppendAuditEvent(ctx, event); err != nil {
		t.Fatal(err)
	}
}

func listEvents(t *testing.T, repositories *Repositories, ctx context.Context, filter auditdomain.Filter) []auditdomain.Event {
	t.Helper()
	page, err := repositories.ListAuditEvents(ctx, filter, 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

func TestAuditEventRoundTrip(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	at := time.Date(2026, 12, 15, 10, 30, 0, 0, time.FixedZone("BRT", -3*3600))
	appendEvent(t, repositories, ctx, auditdomain.Event{
		At: at, ActorKind: auditdomain.ActorUser, ActorID: "u1", ActorName: "alice@example.com",
		Action: auditdomain.ActionROMDeleted, TargetType: auditdomain.TargetROM, TargetID: "rom_1", TargetName: "Chrono Trigger",
		IP: "10.0.0.5", RequestID: "req-1", Details: map[string]any{"platform": "snes", "disc_count": 1},
	})
	events := listEvents(t, repositories, ctx, auditdomain.Filter{})
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	got := events[0]
	if got.ID == 0 || !got.At.Equal(at) || got.ActorKind != auditdomain.ActorUser || got.ActorID != "u1" || got.ActorName != "alice@example.com" ||
		got.Action != auditdomain.ActionROMDeleted || got.TargetType != "rom" || got.TargetID != "rom_1" || got.TargetName != "Chrono Trigger" ||
		got.IP != "10.0.0.5" || got.RequestID != "req-1" || got.Details["platform"] != "snes" || got.Details["disc_count"] != float64(1) {
		t.Fatalf("event = %+v", got)
	}
}

func TestAuditEventWithoutOptionalFields(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	appendEvent(t, repositories, ctx, auditdomain.Event{ActorKind: auditdomain.ActorAnonymous, Action: auditdomain.ActionLoginFailed})
	events := listEvents(t, repositories, ctx, auditdomain.Filter{})
	if len(events) != 1 || events[0].ActorID != "" || events[0].Details != nil || events[0].IP != "" {
		t.Fatalf("events = %+v", events)
	}
}

func TestAuditEventsPageNewestFirst(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	for index := range 5 {
		appendEvent(t, repositories, ctx, auditdomain.Event{Action: auditdomain.ActionLogin, TargetID: fmt.Sprint(index)})
	}
	var seen []string
	var cursor *string
	for pages := 0; ; pages++ {
		if pages > 3 {
			t.Fatal("paging did not end")
		}
		page, err := repositories.ListAuditEvents(ctx, auditdomain.Filter{}, 2, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Items {
			seen = append(seen, event.TargetID)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = page.NextCursor
	}
	if fmt.Sprint(seen) != "[4 3 2 1 0]" {
		t.Fatalf("order = %v", seen)
	}
	bad := "not-a-number"
	if _, err := repositories.ListAuditEvents(ctx, auditdomain.Filter{}, 2, &bad); !fault.IsCode(err, fault.CodeValidation) {
		t.Fatalf("bad cursor = %v", err)
	}
}

func TestAuditEventFilters(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	appendEvent(t, repositories, ctx, auditdomain.Event{At: day, ActorID: "alice", Action: auditdomain.ActionROMDeleted, TargetType: "rom", TargetID: "r1"})
	appendEvent(t, repositories, ctx, auditdomain.Event{At: day.AddDate(0, 0, 1), ActorID: "alice", Action: auditdomain.ActionROMUpdated, TargetType: "rom", TargetID: "r2"})
	appendEvent(t, repositories, ctx, auditdomain.Event{At: day.AddDate(0, 0, 2), ActorID: "bob", Action: auditdomain.ActionUserCreated, TargetType: "user", TargetID: "u9"})
	// An action whose name only looks like the group under LIKE without escaping.
	appendEvent(t, repositories, ctx, auditdomain.Event{At: day.AddDate(0, 0, 3), ActorID: "bob", Action: "romx.thing"})

	from, to := day.AddDate(0, 0, 1), day.AddDate(0, 0, 2)
	for name, test := range map[string]struct {
		filter auditdomain.Filter
		want   int
	}{
		"actor":        {auditdomain.Filter{ActorID: "alice"}, 2},
		"exact action": {auditdomain.Filter{Action: auditdomain.ActionROMUpdated}, 1},
		"group":        {auditdomain.Filter{Action: "rom."}, 2},
		"target type":  {auditdomain.Filter{TargetType: "user"}, 1},
		"target id":    {auditdomain.Filter{TargetID: "r1"}, 1},
		"from":         {auditdomain.Filter{From: &from}, 3},
		"to":           {auditdomain.Filter{To: &from}, 1},
		"range":        {auditdomain.Filter{From: &from, To: &to}, 1},
		"combined":     {auditdomain.Filter{ActorID: "bob", Action: "user."}, 1},
	} {
		if got := len(listEvents(t, repositories, ctx, test.filter)); got != test.want {
			t.Errorf("%s: %d events, want %d", name, got, test.want)
		}
	}
}

func TestPruneAuditInBatches(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exercisePruneAudit(t, ctx, repositories)
}

func exercisePruneAudit(t *testing.T, ctx context.Context, repositories *Repositories) {
	t.Helper()
	old := time.Now().AddDate(0, 0, -100)
	models := make([]AuditEventModel, 0, 2500)
	for range 2500 {
		models = append(models, AuditEventModel{At: old.UTC().Format(sqlTimestampLayout), ActorKind: "system", Action: "test.old"})
	}
	if err := repositories.DB.WithContext(ctx).CreateInBatches(models, 500).Error; err != nil {
		t.Fatal(err)
	}
	for range 10 {
		appendEvent(t, repositories, ctx, auditdomain.Event{Action: "test.new"})
	}
	cutoff := time.Now().AddDate(0, 0, -90)
	var batches []int64
	for {
		deleted, err := repositories.DeleteAuditEventsBefore(ctx, cutoff, 1000)
		if err != nil {
			t.Fatal(err)
		}
		batches = append(batches, deleted)
		if deleted < 1000 {
			break
		}
	}
	if fmt.Sprint(batches) != "[1000 1000 500]" {
		t.Fatalf("batches = %v", batches)
	}
	if remaining := listEvents(t, repositories, ctx, auditdomain.Filter{Action: "test."}); len(remaining) != 10 {
		t.Fatalf("%d events left, want 10", len(remaining))
	}
}

func TestEventsKeepActorNameAfterUserDeletion(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	for _, user := range []*UserModel{{ID: "leaver", Email: "leaver@example.com", PasswordHash: "x", Role: "user"}, {ID: "heir", Email: "heir@example.com", PasswordHash: "x", Role: "admin"}} {
		if err := repositories.DB.Create(user).Error; err != nil {
			t.Fatal(err)
		}
	}
	appendEvent(t, repositories, ctx, auditdomain.Event{ActorID: "leaver", ActorName: "leaver@example.com", Action: auditdomain.ActionLogin})
	if _, err := repositories.DeleteUserTransferringData(ctx, "leaver", "heir"); err != nil {
		t.Fatal(err)
	}
	events := listEvents(t, repositories, ctx, auditdomain.Filter{ActorID: "leaver"})
	if len(events) != 1 || events[0].ActorName != "leaver@example.com" {
		t.Fatalf("events after deletion = %+v", events)
	}
}

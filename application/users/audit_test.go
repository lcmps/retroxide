package users

import (
	"context"
	"fmt"
	"strings"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

type recordedEvents struct{ events []auditdomain.Event }

func (recorded *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	recorded.events = append(recorded.events, event)
}

func (recorded *recordedEvents) actions() string {
	names := make([]string, 0, len(recorded.events))
	for _, event := range recorded.events {
		names = append(names, event.Action)
	}
	return strings.Join(names, ",")
}

func TestAccountAdministrationIsRecorded(t *testing.T) {
	service, _, _ := fixture()
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	ctx := context.Background()

	created, err := service.Create(ctx, admin, CreateRequest{Email: "new@example.com", Password: "a long password", Role: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Update(ctx, admin, "usr-member", UpdateRequest{Role: ptr("admin"), Password: ptr("reset-password-1"), Email: ptr("renamed@example.com")}); err != nil {
		t.Fatal(err)
	}
	if err := service.EndSessions(ctx, admin, "usr-member"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Delete(ctx, admin, "usr-member"); err != nil {
		t.Fatal(err)
	}

	want := "user.created,user.role_changed,user.password_reset,user.updated,user.sessions_ended,user.deleted"
	if recorded.actions() != want {
		t.Fatalf("actions = %s, want %s", recorded.actions(), want)
	}
	for _, event := range recorded.events {
		if event.ActorID != admin.UserID || event.ActorKind != auditdomain.ActorUser || event.TargetType != auditdomain.TargetUser {
			t.Fatalf("event = %+v", event)
		}
	}
	if recorded.events[0].TargetID != created.ID || recorded.events[0].Details["role"] != "user" {
		t.Fatalf("created event = %+v", recorded.events[0])
	}
	if roles := recorded.events[1].Details; roles["from"] != "user" || roles["to"] != "admin" {
		t.Fatalf("role change details = %v", roles)
	}
	if updated := recorded.events[3]; fmt.Sprint(updated.Details["fields"]) != "[email]" || updated.Details["previous_email"] != "member@example.com" || updated.TargetName != "renamed@example.com" {
		t.Fatalf("update event = %+v", updated)
	}
	if deleted := recorded.events[5]; deleted.Details["moved_to"] != admin.UserID || deleted.Details["roms"] != uint64(3) {
		t.Fatalf("delete event = %+v", deleted)
	}
	if text := fmt.Sprint(recorded.events); strings.Contains(text, "reset-password-1") || strings.Contains(text, "a long password") {
		t.Fatalf("an event holds a password: %s", text)
	}
}

func TestRejectedAdministrationIsNotRecorded(t *testing.T) {
	service, _, _ := fixture()
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	ctx := context.Background()
	_, _ = service.Delete(ctx, member, "usr-admin")
	_, _ = service.Delete(ctx, admin, "usr-admin")
	_, _ = service.Update(ctx, admin, "usr-admin", UpdateRequest{Role: ptr("user")})
	if len(recorded.events) != 0 {
		t.Fatalf("refused actions were recorded: %+v", recorded.events)
	}
}

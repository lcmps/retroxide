package auth

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	authdomain "github.com/lcmps/retroxide/domain/auth"
	"github.com/lcmps/retroxide/domain/identity"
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

func loginFixture() (*SessionService, *recordedEvents) {
	user := authdomain.User{ID: "user-1", Email: "mario@example.com", PasswordHash: "hashed:secret", Role: identity.RoleUser}
	users := authTestUserRepository{
		usersByEmail: map[string]authdomain.User{user.Email: user},
		usersByID:    map[string]authdomain.User{user.ID: user},
	}
	recorded := &recordedEvents{}
	service := NewSessionService(users, &authTestHasher{}, &authTestTokenService{}, &authTestRefreshRepository{records: map[string]authdomain.RefreshToken{}}).WithAudit(recorded)
	return service, recorded
}

func TestLoginIsRecorded(t *testing.T) {
	service, recorded := loginFixture()
	if _, err := service.Login(context.Background(), LoginRequest{Email: "mario@example.com", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	event := recorded.events[0]
	if len(recorded.events) != 1 || event.Action != auditdomain.ActionLogin || event.ActorKind != auditdomain.ActorUser || event.ActorID != "user-1" || event.ActorName != "mario@example.com" {
		t.Fatalf("events = %+v", recorded.events)
	}
}

func TestLoginFailureRecordsIdentifierOnly(t *testing.T) {
	service, recorded := loginFixture()
	long := strings.Repeat("p", 300) + "@example.com"
	for _, request := range []LoginRequest{
		{Email: "mario@example.com", Password: "my-real-password"},
		{Email: "nobody@example.com", Password: "another-password"},
		{Login: long, Password: "x"},
	} {
		if _, err := service.Login(context.Background(), request); err == nil {
			t.Fatalf("login %+v succeeded", request)
		}
	}
	if recorded.actions() != "auth.login_failed,auth.login_failed,auth.login_failed" {
		t.Fatalf("actions = %s", recorded.actions())
	}
	for _, event := range recorded.events {
		if event.ActorKind != auditdomain.ActorAnonymous || event.ActorID != "" || len(event.Details) != 1 {
			t.Fatalf("event = %+v", event)
		}
		if strings.Contains(fmt.Sprint(event), "password") {
			t.Fatalf("event mentions a password: %+v", event)
		}
	}
	if recorded.events[0].Details["identifier"] != "mario@example.com" {
		t.Fatalf("identifier = %v", recorded.events[0].Details["identifier"])
	}
	if identifier := recorded.events[2].Details["identifier"].(string); len(identifier) != auditdomain.MaxTextLength {
		t.Fatalf("long identifier kept %d characters, want %d", len(identifier), auditdomain.MaxTextLength)
	}
}

func TestLogoutAndRefreshReplayAreRecorded(t *testing.T) {
	user := authdomain.User{ID: "user-1", Email: "mario@example.com", Role: identity.RoleUser}
	users := authTestUserRepository{usersByID: map[string]authdomain.User{user.ID: user}}
	refreshes := &authTestRefreshRepository{records: map[string]authdomain.RefreshToken{
		"jti-old": {JTI: "jti-old", UserID: user.ID, ExpiresAt: uint64(time.Now().Add(time.Hour).Unix()), Revoked: true},
	}}
	tokens := &authTestTokenService{claims: map[string]AccessClaims{"replayed": {UserID: user.ID, JTI: authStringPointer("jti-old")}}}
	recorded := &recordedEvents{}
	service := NewSessionService(users, &authTestHasher{}, tokens, refreshes).WithAudit(recorded)

	if err := service.Logout(context.Background(), identity.Requester{UserID: user.ID, Role: identity.RoleUser}); err != nil {
		t.Fatal(err)
	}
	_, _ = service.Refresh(context.Background(), "replayed")

	if recorded.actions() != "auth.logout,auth.sessions_ended" {
		t.Fatalf("actions = %s", recorded.actions())
	}
	if replay := recorded.events[1]; replay.ActorKind != auditdomain.ActorSystem || replay.TargetID != user.ID || replay.Details["reason"] != "refresh_token_reused" {
		t.Fatalf("replay event = %+v", replay)
	}
}

func TestProfileChangesRecordFieldNamesNotSecrets(t *testing.T) {
	service, _, _ := profileFixture()
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	_, err := service.UpdateProfile(context.Background(), alice, UpdateProfileRequest{
		Email: ptr("alice2@example.com"), CurrentPassword: "old-password", NewPassword: ptr("brand-new-password"), Theme: ptr("amber"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(recorded.events) != 1 {
		t.Fatalf("events = %+v", recorded.events)
	}
	event := recorded.events[0]
	if event.Action != auditdomain.ActionAccountUpdated || event.ActorID != alice.UserID || event.TargetName != "alice2@example.com" ||
		fmt.Sprint(event.Details["fields"]) != "[email password theme]" || event.Details["theme"] != "amber" {
		t.Fatalf("event = %+v", event)
	}
	if text := fmt.Sprint(event); strings.Contains(text, "brand-new-password") || strings.Contains(text, "old-password") {
		t.Fatalf("event holds a password: %s", text)
	}

	// Saving the same preference again changes nothing and records nothing.
	if _, err := service.UpdateProfile(context.Background(), alice, UpdateProfileRequest{Theme: ptr("amber")}); err != nil {
		t.Fatal(err)
	}
	if len(recorded.events) != 1 {
		t.Fatalf("unchanged profile recorded: %+v", recorded.events)
	}
}

func TestClientTokensAreRecordedWithoutTheToken(t *testing.T) {
	recorded := &recordedEvents{}
	service := NewClientService(&authTestClientRepository{}).WithAudit(recorded)
	admin := identity.Requester{UserID: "admin", Role: identity.RoleAdmin}
	created, err := service.Create(context.Background(), admin, "handheld")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Revoke(context.Background(), admin, created.ID); err != nil {
		t.Fatal(err)
	}
	if recorded.actions() != "client.created,client.revoked" || recorded.events[0].TargetName != "handheld" || recorded.events[1].TargetID != created.ID {
		t.Fatalf("events = %+v", recorded.events)
	}
	if strings.Contains(fmt.Sprint(recorded.events), created.Token) {
		t.Fatal("an event holds the client token")
	}
}

package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/notifications"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
	"github.com/lcmps/retroxide/infrastructure/crypto"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

var webhookAdmin = identity.Requester{UserID: "usr-admin", Role: identity.RoleAdmin}

type adminFixture struct {
	admin        *notifications.Admin
	repositories *persistence.Repositories
	logs         *bytes.Buffer
	dispatcher   *notifications.Dispatcher
}

func newAdminFixture(t *testing.T, secret string) adminFixture {
	t.Helper()
	repositories := webhookRepositories(t)
	logs := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	sealer, _ := crypto.NewSealer(secret)
	sender := notifications.NewSender(repositories, repositories, sealer, notifications.Formatter{}, logger)
	dispatcher := notifications.NewDispatcher(repositories, repositories, logger)
	recorder := audit.Fanout(logger, nil, audit.NewStoreRecorder(repositories, logger), dispatcher)
	admin := notifications.NewAdmin(repositories, sealer, sender, dispatcher).WithAudit(recorder)
	return adminFixture{admin: admin, repositories: repositories, logs: logs, dispatcher: dispatcher}
}

func text(value string) *string { return &value }

func TestEndpointSecretsNeverLeave(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits++
		if request.Header.Get("Authorization") != "Bearer tok-SECRET-1" {
			writer.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer server.Close()
	fixture := newAdminFixture(t, strings.Repeat("k", 32))
	ctx := context.Background()
	address := server.URL + "/topic-SECRETPATH?auth=SECRETQUERY"

	var responses []any
	created, err := fixture.admin.Create(ctx, webhookAdmin, notifications.EndpointInput{Name: text("Phone"), Format: text("ntfy"), URL: text(address), Token: text("tok-SECRET-1")})
	if err != nil {
		t.Fatal(err)
	}
	responses = append(responses, created)
	if created.Host != strings.TrimPrefix(server.URL, "http://") || !created.HasToken || !created.Readable || created.SigningSecret != "" ||
		len(created.Events) != len(notificationsdomain.DefaultEvents()) || !created.Enabled {
		t.Fatalf("created = %+v", created)
	}
	result, err := fixture.admin.Test(ctx, webhookAdmin, created.ID)
	if err != nil || !result.OK || result.Status != 200 || hits != 1 {
		t.Fatalf("test = %+v, %v, %d hits", result, err, hits)
	}
	responses = append(responses, result)
	// A test right after is refused rather than sent.
	if _, err := fixture.admin.Test(ctx, webhookAdmin, created.ID); !fault.IsCode(err, fault.CodeRateLimited) {
		t.Fatalf("second test: %v", err)
	}
	// Changing the name keeps the address and token.
	updated, err := fixture.admin.Update(ctx, webhookAdmin, created.ID, notifications.EndpointInput{Name: text("Pocket"), Token: text("tok-SECRET-2")})
	if err != nil || updated.Name != "Pocket" || !updated.HasToken {
		t.Fatalf("updated = %+v, %v", updated, err)
	}
	responses = append(responses, updated)
	listed, err := fixture.admin.List(ctx, webhookAdmin)
	if err != nil || len(listed) != 1 || listed[0].LastDelivery == nil || listed[0].LastDelivery.Status != "delivered" {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	responses = append(responses, listed)
	deliveries, err := fixture.admin.Deliveries(ctx, webhookAdmin, created.ID, 10, nil)
	if err != nil || len(deliveries.Items) != 1 || deliveries.Items[0].Event != notifications.TestAction || deliveries.Items[0].Status != "delivered" ||
		deliveries.Items[0].Attempt != 1 || deliveries.Items[0].LastError != "" {
		t.Fatalf("deliveries = %+v, %v", deliveries, err)
	}

	responses = append(responses, deliveries)
	// The new token goes out with the next test.
	fixture.admin = notifications.NewAdmin(fixture.repositories, mustSealer(t), notifications.NewSender(fixture.repositories, fixture.repositories, mustSealer(t), notifications.Formatter{}, nil), nil)
	if result, _ := fixture.admin.Test(ctx, webhookAdmin, created.ID); result.OK || result.Status != 401 {
		t.Fatalf("test with the new token = %+v", result)
	}

	events, err := fixture.repositories.ListAuditEvents(ctx, auditdomain.Filter{Action: "webhook."}, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	if actions := auditActions(events.Items); actions != "webhook.updated,webhook.tested,webhook.created" {
		t.Fatalf("audited %s", actions)
	}
	if details := events.Items[2].Details; details["host"] != created.Host || details["format"] != "ntfy" || details["events"] != float64(len(created.Events)) {
		t.Fatalf("created details = %+v", details)
	}
	encoded, _ := json.Marshal(responses)
	audited, _ := json.Marshal(events.Items)
	for _, leak := range []string{"SECRETPATH", "SECRETQUERY", "tok-SECRET"} {
		for where, content := range map[string]string{"responses": string(encoded), "audit": string(audited), "log": fixture.logs.String()} {
			if strings.Contains(content, leak) {
				t.Errorf("%s show %s", where, leak)
			}
		}
	}
}

func mustSealer(t *testing.T) *crypto.Sealer {
	t.Helper()
	sealer, err := crypto.NewSealer(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	return sealer
}

func auditActions(events []auditdomain.Event) string {
	var actions []string
	for _, event := range events {
		actions = append(actions, event.Action)
	}
	return strings.Join(actions, ",")
}

func TestWebhookValidation(t *testing.T) {
	fixture := newAdminFixture(t, strings.Repeat("k", 32))
	ctx := context.Background()
	valid := func() notifications.EndpointInput {
		return notifications.EndpointInput{Name: text("Hook"), Format: text("generic"), URL: text("https://hooks.example.com/in")}
	}
	for name, change := range map[string]func(*notifications.EndpointInput){
		"no name":        func(input *notifications.EndpointInput) { input.Name = text("  ") },
		"long name":      func(input *notifications.EndpointInput) { input.Name = text(strings.Repeat("n", 101)) },
		"unknown format": func(input *notifications.EndpointInput) { input.Format = text("slack") },
		"ftp":            func(input *notifications.EndpointInput) { input.URL = text("ftp://hooks.example.com") },
		"no host":        func(input *notifications.EndpointInput) { input.URL = text("https:///in") },
		"user info":      func(input *notifications.EndpointInput) { input.URL = text("https://user:pass@hooks.example.com") },
		"long url": func(input *notifications.EndpointInput) {
			input.URL = text("https://h.example/" + strings.Repeat("a", 2048))
		},
		"no events":         func(input *notifications.EndpointInput) { input.Events = &[]string{} },
		"unknown event":     func(input *notifications.EndpointInput) { input.Events = &[]string{"user.deleted"} },
		"webhook event":     func(input *notifications.EndpointInput) { input.Events = &[]string{"webhook.created"} },
		"gotify no token":   func(input *notifications.EndpointInput) { input.Format = text("gotify") },
		"token on two line": func(input *notifications.EndpointInput) { input.Format, input.Token = text("ntfy"), text("a\nb") },
		"missing url": func(input *notifications.EndpointInput) {
			input.URL = nil
		},
	} {
		input := valid()
		change(&input)
		if _, err := fixture.admin.Create(ctx, webhookAdmin, input); !fault.IsCode(err, fault.CodeValidation) {
			t.Errorf("%s: %v, want a validation error", name, err)
		}
	}
	created, err := fixture.admin.Create(ctx, webhookAdmin, valid())
	if err != nil || !strings.HasPrefix(created.SigningSecret, "whsec_") || created.HasToken {
		t.Fatalf("generic = %+v, %v", created, err)
	}
	// The signing secret shows only when it is made.
	if listed, _ := fixture.admin.List(ctx, webhookAdmin); listed[0].SigningSecret != "" {
		t.Error("the list showed the signing secret")
	}
	if updated, _ := fixture.admin.Update(ctx, webhookAdmin, created.ID, notifications.EndpointInput{Enabled: new(bool)}); updated.SigningSecret != "" || updated.Enabled {
		t.Errorf("update = %+v", updated)
	}
	rotated, err := fixture.admin.RotateSecret(ctx, webhookAdmin, created.ID)
	if err != nil || rotated.SigningSecret == "" || rotated.SigningSecret == created.SigningSecret {
		t.Fatalf("rotated = %+v, %v", rotated, err)
	}
	discord, _ := fixture.admin.Create(ctx, webhookAdmin, notifications.EndpointInput{Name: text("D"), Format: text("discord"), URL: text("https://discord.example/api/webhooks/1/x"), Token: text("ignored")})
	if discord.HasToken || discord.SigningSecret != "" {
		t.Errorf("discord = %+v", discord)
	}
	if _, err := fixture.admin.RotateSecret(ctx, webhookAdmin, discord.ID); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("rotating a discord secret: %v", err)
	}
	for range notificationsdomain.MaxEndpoints - 2 {
		if _, err := fixture.admin.Create(ctx, webhookAdmin, valid()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.admin.Create(ctx, webhookAdmin, valid()); !fault.IsCode(err, fault.CodeTooMany) {
		t.Errorf("21st webhook: %v", err)
	}
	if err := fixture.admin.Delete(ctx, webhookAdmin, "whk-missing"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("deleting a missing webhook: %v", err)
	}
	if err := fixture.admin.Delete(ctx, webhookAdmin, discord.ID); err != nil {
		t.Fatal(err)
	}
	for _, requester := range []identity.Requester{{UserID: "u", Role: identity.RoleUser}, {UserID: "c", Role: identity.RoleClient}} {
		if _, err := fixture.admin.List(ctx, requester); !fault.IsCode(err, fault.CodeForbidden) {
			t.Errorf("%v listed webhooks: %v", requester.Role, err)
		}
	}
}

// After the server secret changes, an endpoint shows as needing its address again, cannot be
// tested, and takes a new address.
func TestWebhookNeedsReentering(t *testing.T) {
	fixture := newAdminFixture(t, strings.Repeat("o", 32))
	ctx := context.Background()
	created, err := fixture.admin.Create(ctx, webhookAdmin, notifications.EndpointInput{Name: text("Hook"), Format: text("generic"), URL: text("http://127.0.0.1:9/in")})
	if err != nil {
		t.Fatal(err)
	}
	sealer := mustSealer(t)
	admin := notifications.NewAdmin(fixture.repositories, sealer, notifications.NewSender(fixture.repositories, fixture.repositories, sealer, notifications.Formatter{}, nil), nil)
	listed, _ := admin.List(ctx, webhookAdmin)
	if listed[0].Readable {
		t.Fatal("secrets sealed under another key read as readable")
	}
	if result, err := admin.Test(ctx, webhookAdmin, created.ID); err != nil || result.OK || result.Error != notifications.ReasonSecretsUnreadable {
		t.Fatalf("test = %+v, %v", result, err)
	}
	if _, err := admin.Update(ctx, webhookAdmin, created.ID, notifications.EndpointInput{Name: text("Renamed")}); !fault.IsCode(err, fault.CodeValidation) {
		t.Fatalf("renaming without the url: %v", err)
	}
	updated, err := admin.Update(ctx, webhookAdmin, created.ID, notifications.EndpointInput{URL: text("http://127.0.0.1:9/again")})
	if err != nil || !updated.Readable || updated.SigningSecret == "" {
		t.Fatalf("re-entered = %+v, %v", updated, err)
	}
}

func TestRetryingAFailedDelivery(t *testing.T) {
	fixture := newAdminFixture(t, strings.Repeat("k", 32))
	ctx := context.Background()
	created, _ := fixture.admin.Create(ctx, webhookAdmin, notifications.EndpointInput{Name: text("Hook"), Format: text("generic"), URL: text("http://127.0.0.1:9/in")})
	if err := fixture.repositories.EnqueueDeliveries(ctx, []notificationsdomain.Delivery{{EndpointID: created.ID, Event: auditdomain.Event{Action: "job.failed", At: time.Now()},
		Status: notificationsdomain.StatusFailed, Attempt: 8, NextAt: time.Now(), CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	page, _ := fixture.admin.Deliveries(ctx, webhookAdmin, created.ID, 10, nil)
	if err := fixture.admin.RetryDelivery(ctx, webhookAdmin, page.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	page, _ = fixture.admin.Deliveries(ctx, webhookAdmin, created.ID, 10, nil)
	if page.Items[0].Status != "pending" || page.Items[0].Attempt != 0 || page.Items[0].NextAt == nil {
		t.Fatalf("after retry: %+v", page.Items[0])
	}
	if err := fixture.admin.RetryDelivery(ctx, webhookAdmin, page.Items[0].ID); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("retrying a pending delivery: %v", err)
	}
}

// A test carries the id of its place in the history, as any delivery does, so receivers that
// drop repeated ids still see each test.
func TestWebhookTestsCarryTheirDeliveryID(t *testing.T) {
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		sent = append(sent, request.Header.Get("X-Retroxide-Delivery"))
	}))
	defer server.Close()
	fixture := newAdminFixture(t, strings.Repeat("k", 32))
	ctx := context.Background()
	created, err := fixture.admin.Create(ctx, webhookAdmin, notifications.EndpointInput{Name: text("Hook"), Format: text("generic"), URL: text(server.URL)})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := fixture.admin.Test(ctx, webhookAdmin, created.ID); err != nil || !result.OK {
		t.Fatalf("test = %+v, %v", result, err)
	}
	page, _ := fixture.admin.Deliveries(ctx, webhookAdmin, created.ID, 10, nil)
	if len(page.Items) != 1 || len(sent) != 1 || sent[0] != fmt.Sprint(page.Items[0].ID) || sent[0] == "0" {
		t.Fatalf("sent %v for deliveries %+v", sent, page.Items)
	}
}

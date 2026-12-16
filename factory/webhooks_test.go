package factory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/notifications"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
	"github.com/lcmps/retroxide/infrastructure/crypto"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

func webhookRepositories(t *testing.T) *persistence.Repositories {
	t.Helper()
	database, err := persistence.OpenDatabase(context.Background(), "sqlite", filepath.Join(t.TempDir(), "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return persistence.NewRepositories(database)
}

func saveSealedEndpoint(t *testing.T, repositories *persistence.Repositories, sealer *crypto.Sealer, id, target string) {
	t.Helper()
	plain, _ := json.Marshal(notificationsdomain.Secrets{URL: target, SigningSecret: "sign"})
	sealed, err := sealer.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := repositories.SaveWebhookEndpoint(context.Background(), notificationsdomain.Endpoint{ID: id, Name: id, Format: notificationsdomain.FormatGeneric,
		URLHost: "receiver", Sealed: sealed, Events: notificationsdomain.DefaultEvents(), Enabled: true, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

// An event reaches a receiver through the dispatcher, the database and the sender, signed.
func TestWebhookRoundTrip(t *testing.T) {
	received := make(chan *http.Request, 1)
	bodies := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		bodies <- string(body)
		received <- request
	}))
	defer server.Close()
	repositories := webhookRepositories(t)
	sealer, _ := crypto.NewSealer(strings.Repeat("k", 32))
	saveSealedEndpoint(t, repositories, sealer, "whk-1", server.URL+"/in")
	sender := notifications.NewSender(repositories, repositories, sealer, notifications.Formatter{}, nil)
	dispatcher := notifications.NewDispatcher(repositories, repositories, nil)
	dispatcher.OnQueued(sender.Wake)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { sender.Run(ctx); close(stopped) }()
	defer func() { cancel(); <-stopped }()

	dispatcher.Record(ctx, auditdomain.Event{ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionStorageLowSpace, IP: "10.0.0.1",
		Details: map[string]any{"free_bytes": 1 << 30, "threshold_bytes": 10 << 30}})
	select {
	case request := <-received:
		body := <-bodies
		want := "sha256=" + notifications.Sign("sign", request.Header.Get("X-Retroxide-Timestamp"), []byte(body))
		if request.Header.Get("X-Retroxide-Signature") != want || strings.Contains(body, "10.0.0.1") || !strings.Contains(body, "storage.low_space") {
			t.Fatalf("request %v body %s", request.Header, body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, _ := repositories.ListDeliveries(context.Background(), notificationsdomain.DeliveryFilter{Status: notificationsdomain.StatusDelivered}, 10, nil)
		if len(page.Items) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the delivery was not marked delivered")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Deleting an endpoint while its delivery is out lets the attempt finish quietly and leaves
// nothing behind.
func TestDeleteEndpointMidDelivery(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		close(arrived)
		<-release
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	repositories := webhookRepositories(t)
	sealer, _ := crypto.NewSealer(strings.Repeat("k", 32))
	saveSealedEndpoint(t, repositories, sealer, "whk-1", server.URL)
	ctx := context.Background()
	if err := repositories.EnqueueDeliveries(ctx, []notificationsdomain.Delivery{{EndpointID: "whk-1", Event: auditdomain.Event{Action: auditdomain.ActionJobFailed, At: time.Now()},
		NextAt: time.Now().Add(-time.Second), CreatedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	claimed, err := repositories.ClaimDeliveries(ctx, time.Now(), 4)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claimed %d, %v", len(claimed), err)
	}
	sender := notifications.NewSender(repositories, repositories, sealer, notifications.Formatter{}, nil)
	done := make(chan struct{})
	go func() { sender.Deliver(ctx, claimed[0]); close(done) }()
	<-arrived
	if deleted, err := repositories.DeleteWebhookEndpoint(ctx, "whk-1"); !deleted || err != nil {
		t.Fatalf("delete = %v, %v", deleted, err)
	}
	close(release)
	<-done
	page, err := repositories.ListDeliveries(ctx, notificationsdomain.DeliveryFilter{}, 10, nil)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("deliveries left: %+v, %v", page.Items, err)
	}
}

// Endpoints sealed under another secret, as after the JWT secret changed, cannot be sent to.
func TestEndpointsSealedUnderAnotherSecret(t *testing.T) {
	repositories := webhookRepositories(t)
	old, _ := crypto.NewSealer(strings.Repeat("o", 32))
	saveSealedEndpoint(t, repositories, old, "whk-1", "http://127.0.0.1:9")
	current, _ := crypto.NewSealer(strings.Repeat("n", 32))
	endpoint, _ := repositories.FindWebhookEndpoint(context.Background(), "whk-1")
	if _, err := notifications.NewSender(repositories, repositories, current, notifications.Formatter{}, nil).Secrets(*endpoint); err == nil {
		t.Fatal("opened secrets sealed under another key")
	}
}

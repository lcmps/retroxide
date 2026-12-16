package persistence

import (
	"context"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

func TestWebhookDeliveries(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseWebhookDeliveries(t, ctx, repositories)
}

func exerciseWebhookDeliveries(t *testing.T, ctx context.Context, repositories *Repositories) {
	t.Helper()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	event := func(title string) auditdomain.Event {
		return auditdomain.Event{At: now, ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionUploadIdentified,
			TargetType: auditdomain.TargetROM, TargetID: "rom-1", TargetName: title, IP: "10.0.0.9", RequestID: "req-1",
			Details: map[string]any{"platform": "snes"}}
	}
	queue := func(endpoint, title string, next time.Time) {
		t.Helper()
		if err := repositories.EnqueueDeliveries(ctx, []notificationsdomain.Delivery{{EndpointID: endpoint, Event: event(title), NextAt: next, CreatedAt: now}}); err != nil {
			t.Fatal(err)
		}
	}
	queue("a", "A1", now)
	queue("a", "A2", now)
	queue("b", "B1", now.Add(time.Minute)) // not due yet
	queue("c", "C1", now)

	claimed, err := repositories.ClaimDeliveries(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if names := titles(claimed); names != "A1,C1" {
		t.Fatalf("claimed %s, want the first of a and of c", names)
	}
	stored := claimed[0].Event
	if stored.IP != "" || stored.RequestID != "" || stored.Details["platform"] != "snes" || stored.TargetName != "A1" || !stored.At.Equal(now) {
		t.Fatalf("stored event = %+v", stored)
	}
	// While A1 is out, A2 waits behind it.
	if again, _ := repositories.ClaimDeliveries(ctx, now, 10); len(again) != 0 {
		t.Fatalf("claimed %s while the heads were out", titles(again))
	}
	// A1 fails and waits a minute; A2 still waits behind it, in order.
	if err := repositories.MarkRetry(ctx, claimed[0].ID, 1, now.Add(time.Minute), 503, "unavailable"); err != nil {
		t.Fatal(err)
	}
	if err := repositories.MarkDelivered(ctx, claimed[1].ID, 1, 204, now); err != nil {
		t.Fatal(err)
	}
	if again, _ := repositories.ClaimDeliveries(ctx, now.Add(30*time.Second), 10); len(again) != 0 {
		t.Fatalf("claimed %s before anything was due", titles(again))
	}
	later := now.Add(time.Minute)
	claimed, _ = repositories.ClaimDeliveries(ctx, later, 1)
	if names := titles(claimed); names != "A1" {
		t.Fatalf("claimed %s with a limit of 1, want A1 (oldest due)", names)
	}
	if claimed[0].Attempt != 1 || claimed[0].LastStatus != 503 || claimed[0].LastError != "unavailable" {
		t.Fatalf("retried delivery = %+v", claimed[0])
	}
	// A claim left behind by a sender that stopped counts as unclaimed after a minute.
	if again, _ := repositories.ClaimDeliveries(ctx, later.Add(2*time.Minute), 10); titles(again) != "A1,B1" {
		t.Fatalf("after the claim went stale: %s", titles(again))
	}
	if err := repositories.MarkFailed(ctx, claimed[0].ID, notificationsdomain.MaxAttempts, 0, "connection refused"); err != nil {
		t.Fatal(err)
	}
	pending, failed, err := repositories.CountDeliveries(ctx)
	if err != nil || pending != 2 || failed != 1 {
		t.Fatalf("counts = %d pending, %d failed, %v", pending, failed, err)
	}
	if next, err := repositories.NextDeliveryAt(ctx); err != nil || next == nil || !next.Equal(now) {
		t.Fatalf("next = %v, %v", next, err)
	}

	page, err := repositories.ListDeliveries(ctx, notificationsdomain.DeliveryFilter{EndpointID: "a"}, 1, nil)
	if err != nil || len(page.Items) != 1 || page.Items[0].Event.TargetName != "A2" || page.NextCursor == nil {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	page, _ = repositories.ListDeliveries(ctx, notificationsdomain.DeliveryFilter{EndpointID: "a"}, 1, page.NextCursor)
	if len(page.Items) != 1 || page.Items[0].Status != notificationsdomain.StatusFailed || page.NextCursor != nil {
		t.Fatalf("second page = %+v", page)
	}
	if delivered, _ := repositories.ListDeliveries(ctx, notificationsdomain.DeliveryFilter{Status: notificationsdomain.StatusDelivered}, 10, nil); len(delivered.Items) != 1 ||
		delivered.Items[0].DeliveredAt == nil || delivered.Items[0].LastStatus != 204 {
		t.Fatalf("delivered = %+v", delivered.Items)
	}

	latest, err := repositories.LatestDeliveries(ctx)
	if err != nil || len(latest) != 3 || latest["a"].Event.TargetName != "A2" || latest["c"].Status != notificationsdomain.StatusDelivered {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	// A test sent at once is stored as it ended.
	sentAt := now.Add(time.Hour)
	if err := repositories.EnqueueDeliveries(ctx, []notificationsdomain.Delivery{{EndpointID: "d", Event: event("T"), Attempt: 1,
		Status: notificationsdomain.StatusFailed, LastStatus: 404, LastError: "404 Not Found", NextAt: sentAt, CreatedAt: sentAt}}); err != nil {
		t.Fatal(err)
	}
	if latest, _ := repositories.LatestDeliveries(ctx); latest["d"].LastStatus != 404 || latest["d"].LastError != "404 Not Found" || latest["d"].Attempt != 1 {
		t.Fatalf("test delivery = %+v", latest["d"])
	}
	inserted, err := repositories.InsertDelivery(ctx, notificationsdomain.Delivery{EndpointID: "d", Event: event("T2"), Status: notificationsdomain.StatusFailed, NextAt: sentAt, CreatedAt: sentAt})
	if latest, _ := repositories.LatestDeliveries(ctx); err != nil || latest["d"].ID != inserted || latest["d"].Event.TargetName != "T2" {
		t.Fatalf("inserted %d, %v; latest %+v", inserted, err, latest["d"])
	}
	if retried, err := repositories.RetryDelivery(ctx, claimed[0].ID, later); !retried || err != nil {
		t.Fatalf("retry = %v, %v", retried, err)
	}
	if retried, _ := repositories.RetryDelivery(ctx, claimed[0].ID, later); retried {
		t.Error("retried a delivery that was not failed")
	}
	if pruned, err := repositories.DeleteDeliveriesBefore(ctx, now.Add(time.Second)); err != nil || pruned != 4 {
		t.Fatalf("pruned %d, %v", pruned, err)
	}
}

func titles(deliveries []notificationsdomain.Delivery) string {
	names := ""
	for index, delivery := range deliveries {
		if index > 0 {
			names += ","
		}
		names += delivery.Event.TargetName
	}
	return names
}

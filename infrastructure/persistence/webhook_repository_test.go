package persistence

import (
	"bytes"
	"context"
	"testing"
	"time"

	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

func TestWebhookEndpoints(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseWebhookEndpoints(t, ctx, repositories)
}

func exerciseWebhookEndpoints(t *testing.T, ctx context.Context, repositories *Repositories) {
	t.Helper()
	at := time.Date(2026, 12, 16, 9, 30, 0, 0, time.UTC)
	first := notificationsdomain.Endpoint{
		ID: "whk-1", Name: "Phone", Format: notificationsdomain.FormatNtfy, URLHost: "ntfy.example.com",
		Sealed: []byte{1, 2, 3, 0, 255}, Events: notificationsdomain.DefaultEvents(), Enabled: true,
		CreatedBy: "usr-admin", CreatedAt: at, UpdatedAt: at,
	}
	second := first
	second.ID, second.Name, second.Format, second.CreatedAt, second.CreatedBy = "whk-2", "Server", notificationsdomain.FormatGeneric, at.Add(time.Minute), ""
	for _, endpoint := range []notificationsdomain.Endpoint{second, first} {
		if err := repositories.SaveWebhookEndpoint(ctx, endpoint); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := repositories.ListWebhookEndpoints(ctx)
	if err != nil || len(listed) != 2 || listed[0].ID != "whk-1" {
		t.Fatalf("listed %+v, %v", listed, err)
	}
	got := listed[0]
	if got.Name != "Phone" || got.Format != notificationsdomain.FormatNtfy || !bytes.Equal(got.Sealed, first.Sealed) ||
		len(got.Events) != len(first.Events) || !got.Enabled || got.CreatedBy != "usr-admin" || !got.CreatedAt.Equal(at) {
		t.Fatalf("endpoint = %+v", got)
	}

	first.Enabled, first.Events, first.UpdatedAt = false, []string{"storage.low_space"}, at.Add(time.Hour)
	if err := repositories.SaveWebhookEndpoint(ctx, first); err != nil {
		t.Fatal(err)
	}
	found, err := repositories.FindWebhookEndpoint(ctx, "whk-1")
	if err != nil || found == nil || found.Enabled || len(found.Events) != 1 || !found.UpdatedAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("after update: %+v, %v", found, err)
	}
	if missing, err := repositories.FindWebhookEndpoint(ctx, "nope"); missing != nil || err != nil {
		t.Fatalf("missing endpoint = %+v, %v", missing, err)
	}

	for _, endpointID := range []string{"whk-1", "whk-1", "whk-2"} {
		if err := repositories.DB.Create(&WebhookDeliveryModel{EndpointID: endpointID, EventAction: "storage.low_space", Payload: "{}", Status: "pending",
			NextAt: at.Format(sqlTimestampLayout), CreatedAt: at.Format(sqlTimestampLayout)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if deleted, err := repositories.DeleteWebhookEndpoint(ctx, "whk-1"); !deleted || err != nil {
		t.Fatalf("delete = %v, %v", deleted, err)
	}
	if deleted, _ := repositories.DeleteWebhookEndpoint(ctx, "whk-1"); deleted {
		t.Error("deleted twice")
	}
	var left []WebhookDeliveryModel
	repositories.DB.Find(&left)
	if len(left) != 1 || left[0].EndpointID != "whk-2" {
		t.Fatalf("deliveries left: %+v", left)
	}
	if count, err := repositories.CountWebhookEndpoints(ctx); count != 1 || err != nil {
		t.Fatalf("count = %d, %v", count, err)
	}
}

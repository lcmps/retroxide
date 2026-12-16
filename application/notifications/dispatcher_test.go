package notifications

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

type fakeEndpoints struct {
	endpoints []notificationsdomain.Endpoint
	reads     int
	err       error
}

func (fake *fakeEndpoints) ListWebhookEndpoints(context.Context) ([]notificationsdomain.Endpoint, error) {
	fake.reads++
	return fake.endpoints, fake.err
}

type fakeQueue struct {
	queued []notificationsdomain.Delivery
	err    error
}

func (fake *fakeQueue) EnqueueDeliveries(_ context.Context, deliveries []notificationsdomain.Delivery) error {
	if fake.err != nil {
		return fake.err
	}
	fake.queued = append(fake.queued, deliveries...)
	return nil
}

func endpoint(id string, enabled bool, events ...string) notificationsdomain.Endpoint {
	return notificationsdomain.Endpoint{ID: id, Name: id, Format: notificationsdomain.FormatGeneric, Enabled: enabled, Events: events}
}

func TestDispatcherIgnoresWebhookEvents(t *testing.T) {
	endpoints := &fakeEndpoints{endpoints: []notificationsdomain.Endpoint{endpoint("all", true, "webhook.tested", "webhook.created", "settings.updated")}}
	queue := &fakeQueue{}
	dispatcher := NewDispatcher(endpoints, queue, nil)
	for _, action := range []string{"webhook.tested", "webhook.created", "settings.updated"} {
		dispatcher.Record(context.Background(), auditdomain.Event{Action: action})
	}
	if len(queue.queued) != 0 {
		t.Fatalf("queued %+v", queue.queued)
	}
}

func TestDispatcherMatchesSubscribedEnabledEndpoints(t *testing.T) {
	endpoints := &fakeEndpoints{endpoints: []notificationsdomain.Endpoint{
		endpoint("phone", true, auditdomain.ActionStorageLowSpace, auditdomain.ActionJobFailed),
		endpoint("off", false, auditdomain.ActionStorageLowSpace),
		endpoint("other", true, auditdomain.ActionJobFailed),
	}}
	queue := &fakeQueue{}
	dispatcher := NewDispatcher(endpoints, queue, nil)
	woken := 0
	dispatcher.OnQueued(func() { woken++ })
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	dispatcher.Record(context.Background(), auditdomain.Event{At: at, Action: auditdomain.ActionStorageLowSpace, IP: "10.1.1.1", RequestID: "req", Details: map[string]any{"free_bytes": 1}})
	if len(queue.queued) != 1 || queue.queued[0].EndpointID != "phone" || woken != 1 {
		t.Fatalf("queued %+v, woken %d", queue.queued, woken)
	}
	delivery := queue.queued[0]
	if delivery.Event.IP != "" || delivery.Event.RequestID != "" || !delivery.Event.At.Equal(at) || delivery.Status != notificationsdomain.StatusPending || delivery.NextAt.IsZero() {
		t.Fatalf("delivery = %+v", delivery)
	}
	dispatcher.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionJobFailed})
	if len(queue.queued) != 3 {
		t.Fatalf("job.failed went to %d endpoints, want 2", len(queue.queued)-1)
	}
	// Nothing subscribed: nothing queued and the sender is left asleep.
	dispatcher.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionLoginFailed})
	if len(queue.queued) != 3 || woken != 2 {
		t.Fatalf("queued %d, woken %d", len(queue.queued), woken)
	}
}

func TestDispatcherCachesEndpointsUntilReloaded(t *testing.T) {
	endpoints := &fakeEndpoints{endpoints: []notificationsdomain.Endpoint{endpoint("a", true, auditdomain.ActionJobFailed)}}
	queue := &fakeQueue{}
	dispatcher := NewDispatcher(endpoints, queue, nil)
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	dispatcher.now = func() time.Time { return now }
	record := func() {
		dispatcher.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionJobFailed})
	}
	record()
	record()
	if endpoints.reads != 1 {
		t.Fatalf("read endpoints %d times, want 1", endpoints.reads)
	}
	dispatcher.Reload()
	record()
	now = now.Add(endpointCacheAge)
	record()
	if endpoints.reads != 3 {
		t.Fatalf("read endpoints %d times, want 3", endpoints.reads)
	}
	// Endpoints that cannot be read leave the last ones in use.
	endpoints.err = errors.New("database locked")
	dispatcher.Reload()
	record()
	if len(queue.queued) != 5 {
		t.Fatalf("queued %d, want 5", len(queue.queued))
	}
}

func TestDispatcherFailureDoesNotReachTheCaller(t *testing.T) {
	var logs bytes.Buffer
	endpoints := &fakeEndpoints{endpoints: []notificationsdomain.Endpoint{endpoint("a", true, auditdomain.ActionJobFailed)}}
	dispatcher := NewDispatcher(endpoints, &fakeQueue{err: errors.New("disk full")}, slog.New(slog.NewTextHandler(&logs, nil)))
	woken := false
	dispatcher.OnQueued(func() { woken = true })
	dispatcher.Record(context.Background(), auditdomain.Event{Action: auditdomain.ActionJobFailed})
	if woken || !strings.Contains(logs.String(), "could not queue webhook deliveries") {
		t.Fatalf("woken %v, logs %q", woken, logs.String())
	}
}

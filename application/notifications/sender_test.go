package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

// memoryDeliveries claims as the database does: an endpoint's oldest pending delivery, and
// none while one of its deliveries is out.
type memoryDeliveries struct {
	mu         sync.Mutex
	deliveries []*notificationsdomain.Delivery
	claimed    map[uint64]bool
	endpoints  map[string]*notificationsdomain.Endpoint
}

func newMemory() *memoryDeliveries {
	return &memoryDeliveries{claimed: map[uint64]bool{}, endpoints: map[string]*notificationsdomain.Endpoint{}}
}

func (memory *memoryDeliveries) add(endpointID, title string) *notificationsdomain.Delivery {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	delivery := &notificationsdomain.Delivery{ID: uint64(len(memory.deliveries) + 1), EndpointID: endpointID, Status: notificationsdomain.StatusPending,
		Event: auditdomain.Event{Action: auditdomain.ActionUploadIdentified, TargetType: auditdomain.TargetROM, TargetName: title, At: time.Now()}}
	memory.deliveries = append(memory.deliveries, delivery)
	return delivery
}

func (memory *memoryDeliveries) get(id uint64) notificationsdomain.Delivery {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	return *memory.deliveries[id-1]
}

func (memory *memoryDeliveries) ClaimDeliveries(_ context.Context, now time.Time, limit int) ([]notificationsdomain.Delivery, error) {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	seen := map[string]bool{}
	var claimed []notificationsdomain.Delivery
	for _, delivery := range memory.deliveries {
		if delivery.Status != notificationsdomain.StatusPending || seen[delivery.EndpointID] {
			continue
		}
		seen[delivery.EndpointID] = true
		if memory.claimed[delivery.ID] || delivery.NextAt.After(now) || len(claimed) == limit {
			continue
		}
		memory.claimed[delivery.ID] = true
		claimed = append(claimed, *delivery)
	}
	return claimed, nil
}

func (memory *memoryDeliveries) update(id uint64, change func(*notificationsdomain.Delivery)) error {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	delete(memory.claimed, id)
	change(memory.deliveries[id-1])
	return nil
}

func (memory *memoryDeliveries) MarkDelivered(_ context.Context, id uint64, attempt uint8, code int, at time.Time) error {
	return memory.update(id, func(delivery *notificationsdomain.Delivery) {
		delivery.Status, delivery.Attempt, delivery.LastStatus, delivery.DeliveredAt = notificationsdomain.StatusDelivered, attempt, code, &at
	})
}

func (memory *memoryDeliveries) MarkRetry(_ context.Context, id uint64, attempt uint8, next time.Time, code int, reason string) error {
	return memory.update(id, func(delivery *notificationsdomain.Delivery) {
		delivery.Attempt, delivery.NextAt, delivery.LastStatus, delivery.LastError = attempt, next, code, reason
	})
}

func (memory *memoryDeliveries) MarkFailed(_ context.Context, id uint64, attempt uint8, code int, reason string) error {
	return memory.update(id, func(delivery *notificationsdomain.Delivery) {
		delivery.Status, delivery.Attempt, delivery.LastStatus, delivery.LastError = notificationsdomain.StatusFailed, attempt, code, reason
	})
}

func (memory *memoryDeliveries) NextDeliveryAt(context.Context) (*time.Time, error) { return nil, nil }

func (memory *memoryDeliveries) FindWebhookEndpoint(_ context.Context, id string) (*notificationsdomain.Endpoint, error) {
	memory.mu.Lock()
	defer memory.mu.Unlock()
	if endpoint, ok := memory.endpoints[id]; ok {
		copied := *endpoint
		return &copied, nil
	}
	return nil, nil
}

// plainOpener "seals" secrets as plain JSON, and cannot open anything else.
type plainOpener struct{}

func (plainOpener) Open(sealed []byte) ([]byte, error) {
	if !json.Valid(sealed) {
		return nil, errors.New("unreadable")
	}
	return sealed, nil
}

func (memory *memoryDeliveries) endpoint(id, target string) {
	sealed, _ := json.Marshal(notificationsdomain.Secrets{URL: target})
	memory.mu.Lock()
	defer memory.mu.Unlock()
	memory.endpoints[id] = &notificationsdomain.Endpoint{ID: id, Format: notificationsdomain.FormatGeneric, URLHost: "receiver", Sealed: sealed, Enabled: true}
}

func newTestSender(memory *memoryDeliveries, now time.Time) (*Sender, *[]string) {
	sender := NewSender(memory, memory, plainOpener{}, Formatter{}, nil)
	sender.now = func() time.Time { return now }
	sender.jitter = func() float64 { return 0 }
	var results []string
	var mu sync.Mutex
	sender.OnAttempt(func(format, result string) {
		mu.Lock()
		defer mu.Unlock()
		results = append(results, format+"/"+result)
	})
	return sender, &results
}

func TestSenderRetriesThenFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Error(writer, "try later", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	memory := newMemory()
	memory.endpoint("down", server.URL)
	delivery := memory.add("down", "Game")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	sender, results := newTestSender(memory, now)

	var waits []time.Duration
	for range notificationsdomain.MaxAttempts {
		sender.Deliver(context.Background(), memory.get(delivery.ID))
		if stored := memory.get(delivery.ID); stored.Status == notificationsdomain.StatusPending {
			waits = append(waits, stored.NextAt.Sub(now))
		}
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, 64 * time.Minute}
	if !slices.Equal(waits, want) {
		t.Fatalf("waits = %v, want %v", waits, want)
	}
	stored := memory.get(delivery.ID)
	if stored.Status != notificationsdomain.StatusFailed || stored.Attempt != notificationsdomain.MaxAttempts || stored.LastStatus != 503 ||
		!strings.Contains(stored.LastError, "try later") {
		t.Fatalf("after the last attempt: %+v", stored)
	}
	if len(*results) != 8 || (*results)[0] != "generic/retried" || (*results)[7] != "generic/failed" {
		t.Errorf("counted %v", *results)
	}
	// Later attempts wait longer, but never more than six hours, give or take nothing.
	if wait := sender.backoff(12, 0); wait != retryCap {
		t.Errorf("12th wait = %v", wait)
	}
	sender.jitter = func() float64 { return 0.1 }
	if wait := sender.backoff(1, 0); wait != time.Minute+6*time.Second {
		t.Errorf("jittered wait = %v", wait)
	}
}

func TestSenderDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer elsewhere.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, elsewhere.URL, http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()
	huge := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
		for range 1024 {
			_, _ = writer.Write([]byte(strings.Repeat("x", 1024)))
		}
	}))
	defer huge.Close()

	memory := newMemory()
	memory.endpoint("redirect", redirecting.URL)
	memory.endpoint("huge", huge.URL)
	first, second := memory.add("redirect", "A"), memory.add("huge", "B")
	sender, _ := newTestSender(memory, time.Now())
	sender.Deliver(context.Background(), memory.get(first.ID))
	sender.Deliver(context.Background(), memory.get(second.ID))
	if followed.Load() {
		t.Fatal("followed the redirect")
	}
	if stored := memory.get(first.ID); stored.LastStatus != http.StatusTemporaryRedirect || !strings.Contains(stored.LastError, "redirects are not followed") {
		t.Errorf("redirect = %+v", stored)
	}
	if stored := memory.get(second.ID); len(stored.LastError) > responseErrorBytes || stored.LastStatus != 500 {
		t.Errorf("huge answer kept %d bytes", len(stored.LastError))
	}
}

func TestSenderHonoursRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Retry-After", "120")
		writer.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	memory := newMemory()
	memory.endpoint("busy", server.URL)
	delivery := memory.add("busy", "A")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	sender, _ := newTestSender(memory, now)
	sender.Deliver(context.Background(), memory.get(delivery.ID))
	if stored := memory.get(delivery.ID); !stored.NextAt.Equal(now.Add(2*time.Minute)) || stored.LastStatus != 429 {
		t.Errorf("after 429: %+v", stored)
	}
	if wait := retryAfter(now.Add(10*time.Minute).Format(http.TimeFormat), now); wait != 10*time.Minute {
		t.Errorf("date Retry-After = %v", wait)
	}
	if wait := sender.backoff(1, 48*time.Hour); wait != retryCap {
		t.Errorf("a day's Retry-After = %v, want the cap", wait)
	}
}

// While one endpoint's delivery is out, its next one waits, and other endpoints still get theirs.
func TestOnePerEndpointInFlight(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	var arrived []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var body genericBody
		_ = json.NewDecoder(request.Body).Decode(&body)
		mu.Lock()
		arrived = append(arrived, body.Target.Name)
		mu.Unlock()
		if body.Target.Name == "A1" {
			<-release
		}
	}))
	defer server.Close()
	memory := newMemory()
	memory.endpoint("a", server.URL)
	memory.endpoint("b", server.URL)
	for _, item := range [][2]string{{"a", "A1"}, {"a", "A2"}, {"b", "B1"}, {"b", "B2"}} {
		memory.add(item[0], item[1])
	}
	sender := NewSender(memory, memory, plainOpener{}, Formatter{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { sender.Run(ctx); close(stopped) }()

	waitFor := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				mu.Lock()
				defer mu.Unlock()
				t.Fatalf("timed out; arrived %v", arrived)
			}
			sender.Wake()
			time.Sleep(5 * time.Millisecond)
		}
	}
	waitFor(func() bool { return memory.get(4).Status == notificationsdomain.StatusDelivered })
	mu.Lock()
	if slices.Contains(arrived, "A2") {
		t.Fatalf("A2 was sent while A1 was out: %v", arrived)
	}
	mu.Unlock()
	close(release)
	waitFor(func() bool { return memory.get(2).Status == notificationsdomain.StatusDelivered })
	cancel()
	<-stopped
	mu.Lock()
	defer mu.Unlock()
	if a1, a2 := slices.Index(arrived, "A1"), slices.Index(arrived, "A2"); a1 > a2 || slices.Index(arrived, "B1") > slices.Index(arrived, "B2") {
		t.Errorf("out of order: %v", arrived)
	}
}

func TestUnreadableSecretsFailAtOnce(t *testing.T) {
	memory := newMemory()
	memory.endpoint("sealed", "http://127.0.0.1:9")
	memory.endpoints["sealed"].Sealed = []byte{1, 2, 3}
	delivery := memory.add("sealed", "A")
	sender, _ := newTestSender(memory, time.Now())
	sender.Deliver(context.Background(), memory.get(delivery.ID))
	if stored := memory.get(delivery.ID); stored.Status != notificationsdomain.StatusFailed || stored.LastError != ReasonSecretsUnreadable || stored.Attempt != 1 {
		t.Errorf("delivery = %+v", stored)
	}
}

// A failure names the host, never the path, query or token the address carries.
func TestFailuresDoNotShowTheAddress(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	target := server.URL + "/hooks/secret-path?token=hunter2"
	server.Close()
	memory := newMemory()
	memory.endpoint("gone", target)
	delivery := memory.add("gone", "A")
	sender, _ := newTestSender(memory, time.Now())
	sender.Deliver(context.Background(), memory.get(delivery.ID))
	stored := memory.get(delivery.ID)
	if stored.LastError == "" || strings.Contains(stored.LastError, "secret-path") || strings.Contains(stored.LastError, "hunter2") {
		t.Errorf("reason = %q", stored.LastError)
	}
	if !strings.HasPrefix(stored.LastError, "could not reach receiver") {
		t.Errorf("reason = %q, want it to name the host", stored.LastError)
	}
}

func TestDeletedOrDisabledEndpoints(t *testing.T) {
	memory := newMemory()
	memory.endpoint("off", "http://127.0.0.1:9")
	memory.endpoints["off"].Enabled = false
	off, gone := memory.add("off", "A"), memory.add("deleted", "B")
	sender, _ := newTestSender(memory, time.Now())
	sender.Deliver(context.Background(), memory.get(off.ID))
	sender.Deliver(context.Background(), memory.get(gone.ID))
	if stored := memory.get(off.ID); stored.Status != notificationsdomain.StatusFailed || stored.LastError != "endpoint was turned off" {
		t.Errorf("disabled = %+v", stored)
	}
	if stored := memory.get(gone.ID); stored.Status != notificationsdomain.StatusPending || stored.Attempt != 0 {
		t.Errorf("deleted = %+v", stored)
	}
}

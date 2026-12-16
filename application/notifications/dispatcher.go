// Package notifications sends events to webhook endpoints: a dispatcher turns each event into
// deliveries, and a sender sends them.
package notifications

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	notificationsdomain "github.com/lcmps/retroxide/domain/notifications"
)

const (
	// queueTimeout bounds how long queueing deliveries may hold up the action that caused them.
	queueTimeout = 2 * time.Second
	// endpointCacheAge is how long the endpoints are kept before they are read again, should
	// another process have changed them.
	endpointCacheAge = 5 * time.Minute
)

// Endpoints reads the configured endpoints.
type Endpoints interface {
	ListWebhookEndpoints(ctx context.Context) ([]notificationsdomain.Endpoint, error)
}

// DeliveryQueue keeps deliveries until they are sent.
type DeliveryQueue interface {
	EnqueueDeliveries(ctx context.Context, deliveries []notificationsdomain.Delivery) error
}

// Dispatcher is an audit recorder that queues a delivery of each event to every endpoint
// subscribed to it. Events about webhooks themselves are never sent, so an endpoint cannot
// notify about itself.
type Dispatcher struct {
	endpoints Endpoints
	queue     DeliveryQueue
	logger    *slog.Logger
	now       func() time.Time

	mu       sync.Mutex
	cached   []notificationsdomain.Endpoint
	loadedAt time.Time
	stale    bool
	wake     func()
}

func NewDispatcher(endpoints Endpoints, queue DeliveryQueue, logger *slog.Logger) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{endpoints: endpoints, queue: queue, logger: logger, now: time.Now, stale: true}
}

// OnQueued sets what is called after deliveries are queued, to wake the sender.
func (dispatcher *Dispatcher) OnQueued(wake func()) {
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	dispatcher.wake = wake
}

// Reload makes the next event read the endpoints again; call it after changing them.
func (dispatcher *Dispatcher) Reload() {
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	dispatcher.stale = true
}

// Record queues event for every enabled endpoint subscribed to it. A failure is logged, and
// the action that caused the event goes on as usual.
func (dispatcher *Dispatcher) Record(ctx context.Context, event auditdomain.Event) {
	if strings.HasPrefix(event.Action, "webhook.") || !notificationsdomain.IsNotifiable(event.Action) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queueTimeout)
	defer cancel()
	endpoints, wake := dispatcher.current(ctx)
	// Webhooks are told what happened, not who asked from where.
	event.IP, event.RequestID = "", ""
	now := dispatcher.now()
	if event.At.IsZero() {
		event.At = now
	}
	var deliveries []notificationsdomain.Delivery
	for _, endpoint := range endpoints {
		if endpoint.Wants(event.Action) {
			deliveries = append(deliveries, notificationsdomain.Delivery{
				EndpointID: endpoint.ID, Event: event, Status: notificationsdomain.StatusPending, NextAt: now, CreatedAt: now,
			})
		}
	}
	if len(deliveries) == 0 {
		return
	}
	if err := dispatcher.queue.EnqueueDeliveries(ctx, deliveries); err != nil {
		dispatcher.logger.WarnContext(ctx, "could not queue webhook deliveries", "action", event.Action, "endpoints", len(deliveries), "error", err)
		return
	}
	if wake != nil {
		wake()
	}
}

// current returns the endpoints, reading them again when told to or when they are old. When
// they cannot be read, the ones read before are used.
func (dispatcher *Dispatcher) current(ctx context.Context) ([]notificationsdomain.Endpoint, func()) {
	dispatcher.mu.Lock()
	defer dispatcher.mu.Unlock()
	now := dispatcher.now()
	if dispatcher.stale || now.Sub(dispatcher.loadedAt) >= endpointCacheAge {
		endpoints, err := dispatcher.endpoints.ListWebhookEndpoints(ctx)
		if err != nil {
			dispatcher.logger.WarnContext(ctx, "could not read webhook endpoints", "error", err)
		} else {
			dispatcher.cached, dispatcher.loadedAt, dispatcher.stale = endpoints, now, false
		}
	}
	return dispatcher.cached, dispatcher.wake
}

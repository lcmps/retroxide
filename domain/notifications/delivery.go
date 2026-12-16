package notifications

import (
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

// DeliveryStatus is where a delivery stands.
type DeliveryStatus string

const (
	// StatusPending deliveries are waiting to be sent, or sent again.
	StatusPending   DeliveryStatus = "pending"
	StatusDelivered DeliveryStatus = "delivered"
	// StatusFailed deliveries were given up on after MaxAttempts.
	StatusFailed DeliveryStatus = "failed"
)

// MaxAttempts is how many times a delivery is sent before it is given up on.
const MaxAttempts = 8

// Delivery is one event on its way to one endpoint. It keeps the event, not the message, so
// the message is written when it is sent; the event carries no IP address or request ID.
type Delivery struct {
	ID          uint64
	EndpointID  string
	Event       auditdomain.Event
	Attempt     uint8
	Status      DeliveryStatus
	NextAt      time.Time
	LastStatus  int
	LastError   string
	CreatedAt   time.Time
	DeliveredAt *time.Time
}

// DeliveryFilter narrows a list of deliveries; empty fields match everything.
type DeliveryFilter struct {
	EndpointID string
	Status     DeliveryStatus
}

// DeliveryPage is one page of deliveries, newest first.
type DeliveryPage struct {
	Items      []Delivery
	NextCursor *string
}

// Package notifications describes the places events are sent to: webhook endpoints.
package notifications

import (
	"slices"
	"time"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

// Format is how a delivery is written for its endpoint.
type Format string

const (
	// FormatGeneric posts the event as JSON, signed with HMAC-SHA256.
	FormatGeneric Format = "generic"
	FormatDiscord Format = "discord"
	FormatNtfy    Format = "ntfy"
	FormatGotify  Format = "gotify"
)

// Formats lists every format, in the order they are offered.
func Formats() []Format { return []Format{FormatGeneric, FormatDiscord, FormatNtfy, FormatGotify} }

// IsFormat reports whether format is one of Formats.
func IsFormat(format Format) bool { return slices.Contains(Formats(), format) }

// MaxEndpoints is how many endpoints a server keeps at most.
const MaxEndpoints = 20

// Endpoint is a place deliveries are sent to. Its address and tokens are kept sealed, as
// Secrets; only the address's host is kept in the clear, to name it by.
type Endpoint struct {
	ID        string
	Name      string
	Format    Format
	URLHost   string
	Sealed    []byte
	Events    []string
	Enabled   bool
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Wants reports whether the endpoint is on and subscribed to action.
func (endpoint Endpoint) Wants(action string) bool {
	return endpoint.Enabled && slices.Contains(endpoint.Events, action)
}

// Secrets are what an endpoint keeps sealed: its address, the token ntfy or Gotify want, and
// the key generic deliveries are signed with.
type Secrets struct {
	URL           string `json:"url"`
	Token         string `json:"token,omitempty"`
	SigningSecret string `json:"signing_secret,omitempty"`
}

// notifiable lists the actions an endpoint can subscribe to, and whether a new endpoint is
// subscribed to each.
var notifiable = []struct {
	action    string
	byDefault bool
}{
	{auditdomain.ActionUploadIdentified, true},
	{auditdomain.ActionUploadDuplicate, true},
	{auditdomain.ActionJobFailed, true},
	{auditdomain.ActionROMScrapeNoMatch, false},
	{auditdomain.ActionDiscCompressed, true},
	{auditdomain.ActionDiscCompressionFailed, true},
	{auditdomain.ActionStorageLowSpace, true},
	{auditdomain.ActionStorageVolumeOffline, true},
	{auditdomain.ActionStorageVolumeOnline, true},
	{auditdomain.ActionStorageDrainFinished, false},
	{auditdomain.ActionROMBadDump, true},
	{auditdomain.ActionLoginFailed, false},
}

// Event is an action an endpoint can subscribe to.
type Event struct {
	Action string `json:"action"`
	// ByDefault says whether a new endpoint is subscribed to it.
	ByDefault bool `json:"by_default"`
}

// Events lists the actions an endpoint can subscribe to, in the order they are offered.
func Events() []Event {
	events := make([]Event, len(notifiable))
	for index, entry := range notifiable {
		events[index] = Event{Action: entry.action, ByDefault: entry.byDefault}
	}
	return events
}

// Notifiable lists the actions an endpoint can subscribe to.
func Notifiable() []string {
	actions := make([]string, 0, len(notifiable))
	for _, entry := range notifiable {
		actions = append(actions, entry.action)
	}
	return actions
}

// IsNotifiable reports whether an endpoint can subscribe to action.
func IsNotifiable(action string) bool { return slices.Contains(Notifiable(), action) }

// DefaultEvents lists the actions a new endpoint is subscribed to.
func DefaultEvents() []string {
	var actions []string
	for _, entry := range notifiable {
		if entry.byDefault {
			actions = append(actions, entry.action)
		}
	}
	return actions
}

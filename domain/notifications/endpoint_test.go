package notifications

import (
	"slices"
	"testing"
)

// The form offers Events in this order and ticks the default ones for a new webhook; noisy or
// rare events are left for the administrator to choose.
func TestEventsAndTheirDefaults(t *testing.T) {
	events := Events()
	if len(events) != len(Notifiable()) || len(events) != 12 {
		t.Fatalf("Events() has %d entries, want the 12 notifiable actions", len(events))
	}
	for index, event := range events {
		if event.Action != Notifiable()[index] {
			t.Fatalf("event %d = %s, want %s", index, event.Action, Notifiable()[index])
		}
	}
	defaults := DefaultEvents()
	for _, action := range []string{"auth.login_failed", "rom.scrape_no_match", "storage.drain_finished"} {
		if slices.Contains(defaults, action) {
			t.Errorf("%s is sent to a new webhook; it should be chosen", action)
		}
	}
	for _, action := range []string{"rom.bad_dump", "disc.compressed", "job.failed"} {
		if !slices.Contains(defaults, action) {
			t.Errorf("%s is not sent to a new webhook", action)
		}
	}
}

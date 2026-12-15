package audit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizedTruncatesTextWithoutSplittingCharacters(t *testing.T) {
	long := strings.Repeat("é", MaxTextLength+40)
	event := Event{ActorName: long, TargetName: long, ActorID: long, TargetID: "short"}.Normalized()
	for name, value := range map[string]string{"actor name": event.ActorName, "target name": event.TargetName, "actor id": event.ActorID} {
		if utf8.RuneCountInString(value) != MaxTextLength || !utf8.ValidString(value) {
			t.Errorf("%s has %d characters (valid %v)", name, utf8.RuneCountInString(value), utf8.ValidString(value))
		}
	}
	if event.TargetID != "short" {
		t.Errorf("short text changed to %q", event.TargetID)
	}
}

func TestNormalizedReplacesOversizedDetails(t *testing.T) {
	event := Event{Details: map[string]any{"blob": strings.Repeat("x", MaxDetailsBytes)}}.Normalized()
	if len(event.Details) != 1 || event.Details["truncated"] != true {
		t.Fatalf("details = %v, want truncated marker", event.Details)
	}
}

func TestNormalizedReplacesUnencodableDetails(t *testing.T) {
	event := Event{Details: map[string]any{"bad": make(chan int)}}.Normalized()
	if event.Details["truncated"] != true {
		t.Fatalf("details = %v, want truncated marker", event.Details)
	}
}

func TestNormalizedKeepsSmallAndNilDetails(t *testing.T) {
	if event := (Event{}).Normalized(); event.Details != nil {
		t.Fatalf("nil details became %v", event.Details)
	}
	event := Event{Details: map[string]any{"keys": []string{"a"}}}.Normalized()
	if _, ok := event.Details["keys"]; !ok {
		t.Fatalf("small details lost: %v", event.Details)
	}
}

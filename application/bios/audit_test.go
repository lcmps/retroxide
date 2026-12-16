package bios

import (
	"context"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

type recordedEvents []auditdomain.Event

func (events *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	*events = append(*events, event)
}

func TestBIOSChangesAreRecorded(t *testing.T) {
	service, _ := newTestService(t, nil)
	var events recordedEvents
	service.WithAudit(&events)
	model := "SCPH-39004"
	if _, err := service.Label(context.Background(), owner, "bio_unknown", LabelInput{Model: &model}); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(context.Background(), owner, "bio_known"); err != nil {
		t.Fatal(err)
	}
	_ = service.Delete(context.Background(), other, "bio_unknown")
	if len(events) != 2 || events[0].Action != auditdomain.ActionBIOSUpdated || events[1].Action != auditdomain.ActionBIOSDeleted {
		t.Fatalf("events = %+v", events)
	}
	if deleted := events[1]; deleted.ActorID != owner.UserID || deleted.TargetID != "bio_known" || deleted.TargetName != "mine.bin" || deleted.Details["platform"] != "ps2" {
		t.Fatalf("delete event = %+v", deleted)
	}
}

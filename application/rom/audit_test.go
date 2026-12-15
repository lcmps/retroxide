package rom

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
)

type recordedEvents struct{ events []auditdomain.Event }

func (recorded *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	recorded.events = append(recorded.events, event)
}

func (recorded *recordedEvents) actions() string {
	names := make([]string, 0, len(recorded.events))
	for _, event := range recorded.events {
		names = append(names, event.Action)
	}
	return strings.Join(names, ",")
}

var romOwner = identity.Requester{UserID: "owner", Role: identity.RoleUser}

func TestROMChangesAreRecorded(t *testing.T) {
	service, _ := discTestService()
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	ctx := context.Background()

	if _, err := service.Update(ctx, romOwner, "free", UpdateROMRequest{Title: "F Renamed", Platform: "psx", Genre: ptrTo("RPG")}); err != nil {
		t.Fatal(err)
	}
	// Saving the same values again changes nothing and records nothing.
	if _, err := service.Update(ctx, romOwner, "free", UpdateROMRequest{Title: "F Renamed", Platform: "psx"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.MergeROM(ctx, romOwner, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SplitDisc(ctx, romOwner, "a", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ReorderDiscs(ctx, romOwner, "a", []string{"file-a2", "file-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RemoveDisc(ctx, romOwner, "a", 2, "file-a2"); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, romOwner, "ps2"); err != nil {
		t.Fatal(err)
	}

	want := "rom.updated,rom.merged,rom.disc_split,rom.discs_reordered,rom.disc_removed,rom.deleted"
	if recorded.actions() != want {
		t.Fatalf("actions = %s, want %s", recorded.actions(), want)
	}
	for _, event := range recorded.events {
		if event.ActorID != "owner" || event.TargetType != auditdomain.TargetROM {
			t.Fatalf("event = %+v", event)
		}
	}
	if updated := recorded.events[0]; updated.TargetName != "F" || fmt.Sprint(updated.Details["fields"]) != "[title genre]" {
		t.Fatalf("update event = %+v", updated)
	}
	if merged := recorded.events[1]; merged.TargetID != "a" || merged.Details["merged_id"] != "b" || merged.Details["merged_title"] != "B" {
		t.Fatalf("merge event = %+v", merged)
	}
	if deleted := recorded.events[5]; deleted.TargetID != "ps2" || deleted.TargetName != "P" || deleted.Details["platform"] != "ps2" {
		t.Fatalf("delete event = %+v", deleted)
	}
}

func TestRefusedROMChangesAreNotRecorded(t *testing.T) {
	service, _ := discTestService()
	recorded := &recordedEvents{}
	service.WithAudit(recorded)
	stranger := identity.Requester{UserID: "stranger", Role: identity.RoleUser}
	_ = service.Delete(context.Background(), stranger, "a")
	_, _ = service.MergeROM(context.Background(), romOwner, "a", "japan")
	if len(recorded.events) != 0 {
		t.Fatalf("refused changes were recorded: %+v", recorded.events)
	}
}

type failingAuditStore struct{}

func (failingAuditStore) AppendAuditEvent(context.Context, auditdomain.Event) error {
	return errors.New("database is down")
}

func (failingAuditStore) ListAuditEvents(context.Context, auditdomain.Filter, int, *string) (auditdomain.Page, error) {
	return auditdomain.Page{}, nil
}

func (failingAuditStore) DeleteAuditEventsBefore(context.Context, time.Time, int) (int64, error) {
	return 0, nil
}

func TestDeleteSucceedsWhenAuditFails(t *testing.T) {
	service, repository := discTestService()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	service.WithAudit(audit.Fanout(logger, nil, audit.NewStoreRecorder(failingAuditStore{}, logger)))
	if err := service.Delete(context.Background(), romOwner, "ps2"); err != nil {
		t.Fatalf("Delete() = %v, want success despite the audit failure", err)
	}
	if _, ok := repository.roms["ps2"]; ok {
		t.Fatal("ROM still exists")
	}
}

func ptrTo(value string) *string { return &value }

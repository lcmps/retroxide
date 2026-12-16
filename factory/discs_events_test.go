package factory

import (
	"context"
	"errors"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/infrastructure/discimage"
)

type compressionEvents struct{ events []auditdomain.Event }

func (log *compressionEvents) Record(_ context.Context, event auditdomain.Event) {
	log.events = append(log.events, event)
}

// A finished compression is recorded with the space it saved, and a failed one with why, both
// named after the ROM the disc belongs to.
func TestCompressionOutcomesAreRecorded(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	log := &compressionEvents{}
	service.WithAudit(log, repositories)
	iso := storeISO(t, repositories, files, isoImage(256), "psx")
	if err := service.RequestCompression(ctx, iso); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompressPending(ctx); err != nil {
		t.Fatal(err)
	}
	if len(log.events) != 1 {
		t.Fatalf("%d events, want 1", len(log.events))
	}
	done := log.events[0]
	if done.Action != auditdomain.ActionDiscCompressed || done.ActorKind != auditdomain.ActorSystem || done.TargetType != auditdomain.TargetROM ||
		done.TargetID != "rom-psx" || done.TargetName != "Game" || done.Details["bytes_before"] != iso.Size {
		t.Fatalf("event = %+v", done)
	}
	after, saved := done.Details["bytes_after"].(uint64), done.Details["bytes_saved"].(uint64)
	if after == 0 || after+saved != iso.Size {
		t.Errorf("after %d + saved %d != before %d", after, saved, iso.Size)
	}

	failing, repositories, files := compressionFixture(t, compressorFunc(func(context.Context, string, string, func(uint64, uint64)) error {
		return errors.New("disk full")
	}))
	log = &compressionEvents{}
	failing.WithAudit(log, repositories)
	other := storeISO(t, repositories, files, isoImage(64), "ps2")
	if err := failing.RequestCompression(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := failing.CompressPending(ctx); err != nil {
		t.Fatal(err)
	}
	if len(log.events) != 1 || log.events[0].Action != auditdomain.ActionDiscCompressionFailed || log.events[0].Details["reason"] != "disk full" || log.events[0].TargetID != "rom-ps2" {
		t.Fatalf("events = %+v", log.events)
	}
}

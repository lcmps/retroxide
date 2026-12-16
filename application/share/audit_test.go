package share

import (
	"context"
	"fmt"
	"strings"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

type recordedEvents []auditdomain.Event

func (events *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	*events = append(*events, event)
}

func TestShareLinksAreRecordedWithoutTokens(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService()
	var events recordedEvents
	service.WithAudit(&events)

	link, err := service.Create(ctx, alice, "rom_game")
	if err != nil {
		t.Fatal(err)
	}
	token := tokenOf(t, link)
	redeemed, err := service.Redeem(ctx, bob, token)
	if err != nil {
		t.Fatal(err)
	}

	if len(events) != 2 || events[0].Action != auditdomain.ActionShareCreated || events[1].Action != auditdomain.ActionShareRedeemed {
		t.Fatalf("events = %+v", events)
	}
	if created := events[0]; created.ActorID != alice.UserID || created.TargetID != "rom_game" || created.TargetName != "Final Fantasy VII" {
		t.Fatalf("created event = %+v", created)
	}
	if spent := events[1]; spent.ActorID != bob.UserID || spent.TargetID != redeemed.ROMID || spent.Details["source_rom_id"] != "rom_game" {
		t.Fatalf("redeemed event = %+v", spent)
	}
	if text := fmt.Sprint(events); strings.Contains(text, token) || strings.Contains(text, hashOf(token)) {
		t.Fatal("an event holds the link's token or its hash")
	}
}

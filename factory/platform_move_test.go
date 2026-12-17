package factory

import (
	"context"
	"reflect"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/rom"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

func TestMovePlatforms(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil)
	halo := []byte("an Xbox 360 disc a metadata source named")
	haloSHA, haloCRC := sum(halo)
	activateDAT(t, repositories, "xbox360", datdomain.TracksAll, datGame{"Halo 3 (USA)", []datdomain.Entry{{Name: "Halo 3 (USA).iso", Size: int64(len(halo)), SHA1: haloSHA, CRC32: haloCRC}}})

	add := func(content, platform string) (string, string) {
		file := storeFile(t, repositories, files, []byte(content))
		romID := guessedROM(t, repositories, file, platform, content, "hasheous")
		return romID, file.ID
	}
	haloFile := storeFile(t, repositories, files, halo)
	haloROM := guessedROM(t, repositories, haloFile, "Xbox 360", "Halo 3", "hasheous")
	sonic, _ := add("a Mega Drive cartridge", "Sega Mega Drive")
	upper, _ := add("a NES cartridge", "NES")
	pico, _ := add("a Pico cartridge", "Sega Pico")
	unknown, _ := add("a file nobody named", romdomain.PlatformUnknown)
	kept, _ := add("an Xbox 360 disc already moved", "xbox360")
	// The second disc of a title on a named platform moves with it, and is checked too.
	secondDisc := storeFile(t, repositories, files, []byte("Halo 3 disc 2"))
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: haloROM, ROMFileID: haloFile.ID, Number: 1}); err != nil {
		t.Fatal(err)
	}
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: haloROM, ROMFileID: secondDisc.ID, Number: 2}); err != nil {
		t.Fatal(err)
	}

	events := &recordedEvents{}
	moved, err := rom.MovePlatforms(ctx, repositories, verifier, events, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"xbox360": 2, "genesis": 1, "nes": 1}; !reflect.DeepEqual(moved, want) {
		t.Fatalf("moved = %v, want %v", moved, want)
	}
	for romID, want := range map[string]string{haloROM: "xbox360", sonic: "genesis", upper: "nes", pico: "Sega Pico", unknown: romdomain.PlatformUnknown, kept: "xbox360"} {
		if got := findROM(t, repositories, romID).Platform; got != want {
			t.Errorf("%s platform = %q, want %q", romID, got, want)
		}
	}
	if got, err := repositories.VerifiableFile(ctx, haloFile.ID); err != nil || got.Status != datdomain.StatusVerified || got.Game != "Halo 3 (USA)" {
		t.Fatalf("moved disc = %+v, %v", got, err)
	}
	if got, err := repositories.VerifiableFile(ctx, secondDisc.ID); err != nil || got.Status != datdomain.StatusUnknown {
		t.Fatalf("moved second disc = %+v, %v", got, err)
	}
	if events.count(auditdomain.ActionROMPlatformsMoved) != 1 {
		t.Fatalf("events = %+v", events.events)
	}
	if details := events.events[0].Details; details["files"] != 4 {
		t.Fatalf("event details = %+v", details)
	}

	// Nothing left to move: no event.
	if moved, err := rom.MovePlatforms(ctx, repositories, verifier, events, nil); err != nil || len(moved) != 0 || events.count(auditdomain.ActionROMPlatformsMoved) != 1 {
		t.Fatalf("second run = %v, %v, %d events", moved, err, events.count(auditdomain.ActionROMPlatformsMoved))
	}
}

var _ rom.PlatformStore = (*persistence.Repositories)(nil)

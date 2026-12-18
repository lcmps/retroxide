package factory

import (
	"context"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// noMatch is a metadata service that knows no game.
type noMatch struct{}

func (noMatch) Scrape(context.Context, rom.ScrapeQuery) (*rom.ScrapeResult, error) { return nil, nil }

// A game added before DAT checks existed has no check at all. Fetching its metadata checks it,
// and the check is kept even when the metadata services know nothing about the game.
func TestScrapeChecksExistingGamesAgainstTheirDAT(t *testing.T) {
	ctx := context.Background()
	admin := identity.Requester{UserID: "admin", Role: identity.RoleAdmin}

	for _, scraper := range []rom.Scraper{noMatch{}, nil} {
		repositories, files, verifier := identifyFixture(t)
		file := storeFile(t, repositories, files, cartridge)
		romID := guessedROM(t, repositories, file, "gb", "pocket_quest", romdomain.IdentifiedByFilename)
		service := rom.NewService(repositories, files, nil, scraper).WithVerifications(repositories).WithDATCheck(verifier.Verify)
		if before, err := service.Get(ctx, admin, romID); err != nil || before.Verification != nil {
			t.Fatalf("before = %+v, %v", before.Verification, err)
		}

		_, err := service.Scrape(ctx, admin, romID)
		if scraper != nil && !fault.IsCode(err, fault.CodeNotFound) {
			t.Fatalf("scrape with no match = %v", err)
		}
		if scraper == nil && err == nil {
			t.Fatal("scrape without a metadata service succeeded")
		}
		after, err := service.Get(ctx, admin, romID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Verification == nil || after.Verification.Status != string(datdomain.StatusVerified) || after.Title != "Pocket Quest" {
			t.Fatalf("scraper %T: after = %q, %+v", scraper, after.Title, after.Verification)
		}
	}
}

// Files stored before DAT checks existed, on platforms whose DAT has not changed since, are
// checked by maintenance; files already checked are left alone.
func TestVerifyUncheckedFiles(t *testing.T) {
	ctx := context.Background()
	repositories, files, verifier := identifyFixture(t)

	known := storeFile(t, repositories, files, cartridge)
	knownROM := guessedROM(t, repositories, known, "gb", "pocket_quest", romdomain.IdentifiedByFilename)
	unknown := storeFile(t, repositories, files, []byte("homebrew nobody listed"))
	guessedROM(t, repositories, unknown, "gb", "homebrew", romdomain.IdentifiedByFilename)
	noDAT := storeFile(t, repositories, files, []byte("a game for a platform without a DAT"))
	guessedROM(t, repositories, noDAT, "nds", "handheld", romdomain.IdentifiedByFilename)
	// A stored file no ROM uses, such as a BIOS, is not a game to check.
	orphan := storeFile(t, repositories, files, []byte("not a game"))

	checked, err := verifier.VerifyUnchecked(ctx)
	if err != nil || checked != 3 {
		t.Fatalf("VerifyUnchecked() = %d, %v", checked, err)
	}
	for id, want := range map[string]datdomain.Status{known.ID: datdomain.StatusVerified, unknown.ID: datdomain.StatusUnknown, noDAT.ID: datdomain.StatusNoDAT} {
		file, err := repositories.VerifiableFile(ctx, id)
		if err != nil || file == nil || file.Status != want {
			t.Fatalf("file %s = %+v, %v; want %s", id, file, err, want)
		}
	}
	if identity := findROM(t, repositories, knownROM); identity.Title != "Pocket Quest" {
		t.Fatalf("checked rom = %+v", identity)
	}
	if again, err := verifier.VerifyUnchecked(ctx); err != nil || again != 0 {
		t.Fatalf("second run = %d, %v", again, err)
	}
	if ids, err := repositories.UncheckedROMFiles(ctx, "", 10); err != nil || len(ids) != 0 {
		t.Fatalf("still unchecked = %v, %v (orphan %s)", ids, err, orphan.ID)
	}
}

package rom

import (
	"context"
	"errors"
	"testing"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

type stubVerifications map[string]FileVerification

func (checks stubVerifications) FileVerifications(_ context.Context, ids []string) (map[string]FileVerification, error) {
	found := map[string]FileVerification{}
	for _, id := range ids {
		if check, ok := checks[id]; ok {
			found[id] = check
		}
	}
	return found, nil
}

func TestScrapeChecksAnUnverifiedFileAgainstItsDATFirst(t *testing.T) {
	for _, test := range []struct {
		name   string
		checks stubVerifications
		want   bool
	}{
		{"never checked", stubVerifications{}, true},
		{"not known to the DAT", stubVerifications{"file-1": {Status: "unknown"}}, true},
		{"no DAT then", stubVerifications{"file-1": {Status: "no_dat"}}, true},
		{"already verified", stubVerifications{"file-1": {Status: "verified"}}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository, storage := scrapeFixture(t, romdomain.ROMIdentity{
				Title: "smw", Platform: "snes", IdentifiedBy: romdomain.IdentifiedByFilename, Confidence: 70,
			})
			scraper := &fakeScraper{result: &ScrapeResult{Source: "hasheous", Title: "Scraped"}}
			checked := []string{}
			service := NewService(repository, storage, romTestAudit{}, scraper).WithVerifications(test.checks).
				WithDATCheck(func(_ context.Context, romFileID string) error {
					checked = append(checked, romFileID)
					// The check names the ROM from the DAT, so the scrape no longer treats it as inferred.
					rom := repository.roms["rom-1"]
					rom.Identity.Title, rom.Identity.IdentifiedBy = "Super Mario World", romdomain.IdentifiedByDAT
					repository.roms["rom-1"] = rom
					return nil
				})

			detail, err := service.Scrape(context.Background(), owner, "rom-1")
			if err != nil {
				t.Fatal(err)
			}
			if got := len(checked) == 1 && checked[0] == "file-1"; got != test.want {
				t.Fatalf("checked = %v, want a check: %v", checked, test.want)
			}
			if want := map[bool]string{true: "Super Mario World", false: "Scraped"}[test.want]; detail.Title != want {
				t.Fatalf("title = %q, want %q", detail.Title, want)
			}
		})
	}
}

func TestScrapeGoesOnWhenTheDATCheckFails(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{
		Title: "smw", Platform: "snes", IdentifiedBy: romdomain.IdentifiedByFilename, Confidence: 70,
	})
	service := NewService(repository, storage, romTestAudit{}, &fakeScraper{result: &ScrapeResult{Source: "hasheous", Title: "Scraped"}}).
		WithDATCheck(func(context.Context, string) error { return errors.New("storage offline") })

	detail, err := service.Scrape(context.Background(), owner, "rom-1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "Scraped" {
		t.Fatalf("title = %q", detail.Title)
	}
}

func TestBackgroundRescrapeChecksAgainstTheDAT(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes", IdentifiedBy: romdomain.IdentifiedByFilename})
	checked := 0
	service := NewService(repository, storage, romTestAudit{}, &fakeScraper{result: &ScrapeResult{Source: "hasheous", Title: "Scraped"}}).
		WithDATCheck(func(context.Context, string) error { checked++; return nil })

	if err := service.ScrapeROM(context.Background(), "rom-1"); err != nil {
		t.Fatal(err)
	}
	if checked != 1 {
		t.Fatalf("checks = %d", checked)
	}
}

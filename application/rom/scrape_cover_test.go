package rom

import (
	"context"
	"errors"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// A cover lost to a busy service fails the job, so it is tried again, but keeps what was found.
func TestScrapeTriesAgainForACoverThatFailed(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes", IdentifiedBy: romdomain.IdentifiedByFilename})
	scraper := &fakeScraper{result: &ScrapeResult{Source: "hasheous", Title: "Scraped", CoverFailed: errors.New("429")}}
	service := NewService(repository, storage, romTestAudit{}, scraper)
	if err := service.ScrapeROM(context.Background(), "rom-1"); !fault.IsCode(err, fault.CodeUpstreamUnavailable) {
		t.Fatalf("err = %v, want the job to fail", err)
	}
	if got := repository.roms["rom-1"].Identity; got.Title != "Scraped" || got.CoverArtPath != nil {
		t.Fatalf("saved = %+v", got)
	}
	// Without a failure, having no cover is final.
	scraper.result.CoverFailed = nil
	if err := service.ScrapeROM(context.Background(), "rom-1"); err != nil {
		t.Fatal(err)
	}
}

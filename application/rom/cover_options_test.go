package rom

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// coverFinder is a scraper that also lists covers, counting how often it is asked.
type coverFinder struct {
	fakeScraper
	options []CoverOption
	asked   int
}

func (finder *coverFinder) CoverOptions(_ context.Context, query ScrapeQuery) ([]CoverOption, error) {
	finder.asked++
	finder.query = query
	return finder.options, nil
}

var (
	jpegBytes  = []byte("\xff\xd8\xffcover")
	otherBytes = []byte("\x89PNG\r\n\x1a\nother")
)

func TestCoverOptionsListEachImageOnceAndMarkTheCurrentOne(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes"})
	finder := &coverFinder{options: []CoverOption{
		{Source: CoverSourceHasheous, Content: pngBytes},
		{Source: CoverSourceLibretro, Region: "USA", Content: otherBytes},
		{Source: CoverSourceScreenScraper, Region: "World", Content: pngBytes}, // the same image as Hasheous's
		{Source: CoverSourceWikipedia, Content: jpegBytes},
	}}
	service := NewService(repository, storage, romTestAudit{}, finder)
	if _, err := service.UploadCover(context.Background(), owner, "rom-1", otherBytes); err != nil {
		t.Fatal(err)
	}

	listed, err := service.CoverOptions(context.Background(), owner, "rom-1")
	if err != nil {
		t.Fatal(err)
	}
	if finder.query.SHA1 != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("query = %+v", finder.query)
	}
	var got []string
	for _, option := range listed.Item {
		got = append(got, option.Source+"/"+option.Region)
		if len(option.ID) != imageVersionLength || option.URL != "/api/v1/rom/rom-1/cover/option/"+option.ID+"?v="+option.ID {
			t.Errorf("option = %+v", option)
		}
		if option.Current != (option.Source == CoverSourceLibretro) {
			t.Errorf("%s current = %t", option.Source, option.Current)
		}
	}
	if strings.Join(got, ",") != "hasheous/,libretro/USA,wikipedia/" {
		t.Fatalf("options = %v", got)
	}
}

func TestChooseCoverStoresTheOptionShown(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes"})
	finder := &coverFinder{options: []CoverOption{{Source: CoverSourceHasheous, Content: pngBytes}, {Source: CoverSourceWikipedia, Content: jpegBytes}}}
	service := NewService(repository, storage, romTestAudit{}, finder)
	listed, err := service.CoverOptions(context.Background(), owner, "rom-1")
	if err != nil {
		t.Fatal(err)
	}
	wikipedia := listed.Item[1]

	image, err := service.OpenCoverOption(context.Background(), owner, "rom-1", wikipedia.ID)
	if err != nil {
		t.Fatal(err)
	}
	if content, _ := io.ReadAll(image); string(content) != string(jpegBytes) || !strings.HasPrefix(image.Version, wikipedia.ID) {
		t.Fatalf("image = %q, version %s", content, image.Version)
	}

	detail, err := service.ChooseCover(context.Background(), owner, "rom-1", wikipedia.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.CoverArtURL == nil || !strings.Contains(*detail.CoverArtURL, "v="+wikipedia.ID) {
		t.Fatalf("cover = %v", detail.CoverArtURL)
	}
	if finder.asked != 1 {
		t.Fatalf("sources asked %d times, want once: the options are kept", finder.asked)
	}
	if _, err := service.ChooseCover(context.Background(), owner, "rom-1", "0000000000000000"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("unknown option = %v", err)
	}
	// Someone who cannot see the ROM can neither list nor choose its covers.
	stranger := identity.Requester{UserID: "user-2", Role: identity.RoleUser}
	if _, err := service.ChooseCover(context.Background(), stranger, "rom-1", wikipedia.ID); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("stranger choosing = %v", err)
	}
	if _, err := service.CoverOptions(context.Background(), stranger, "rom-1"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("stranger listing = %v", err)
	}
}

func TestCoverOptionsAreListedAgainOnceLetGo(t *testing.T) {
	var cache coverOptionCache
	start := time.Now()
	for index := range coverOptionsKept + 1 {
		cache.put(string(rune('a'+index)), nil, start.Add(time.Duration(index)*time.Second))
	}
	if _, ok := cache.get("a", start); ok {
		t.Fatal("the longest kept was not let go")
	}
	if _, ok := cache.get("b", start.Add(coverOptionsFor)); !ok {
		t.Fatal("options let go too soon")
	}
	if _, ok := cache.get("b", start.Add(coverOptionsFor+2*time.Second)); ok {
		t.Fatal("options kept too long")
	}
}

func TestCoverOptionsNeedASourceThatListsThem(t *testing.T) {
	repository, storage := scrapeFixture(t, romdomain.ROMIdentity{Title: "smw", Platform: "snes"})
	service := NewService(repository, storage, romTestAudit{}, &fakeScraper{})
	if _, err := service.CoverOptions(context.Background(), owner, "rom-1"); !fault.IsCode(err, fault.CodeInternal) {
		t.Fatalf("err = %v", err)
	}
}

package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/rom"
)

// racerMatch is Hasheous's game for the SHA-1 of "Grand Racer (USA)", with its links to the
// other databases; logo and article fill in its cover and its Wikipedia link.
func racerMatch(logo, article string) string {
	attributes := `[]`
	if logo != "" {
		attributes = `[{"attributeName":"Logo","value":"` + logo + `"}]`
	}
	return `{"name":"Grand Racer","attributes":` + attributes + `,
		"platform":{"name":"Sony PlayStation 2","metadata":[{"source":"ScreenScraper","id":"58","status":"Mapped"}]},
		"metadata":[
			{"source":"TheGamesDb","id":"7","status":"Mapped"},
			{"source":"ScreenScraper","id":"99","status":"Mapped"},
			{"source":"Steam","id":"","status":"NotMapped"},
			{"source":"Wikipedia","id":"` + article + `","status":"Mapped"}]}`
}

const racerLogo = "3F4AAFC1FCC6DF51F8E9E81CA08AE2583AA6688F"

// sourcesClient serves ps2DAT, and every other request with respond; it records the paths asked.
func sourcesClient(t *testing.T, respond func(writer http.ResponseWriter, request *http.Request)) (*Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		asked = append(asked, request.URL.RequestURI())
		mu.Unlock()
		if request.URL.Path == "/db/redump/Sony - PlayStation 2.dat" {
			_, _ = writer.Write([]byte(ps2DAT))
			return
		}
		respond(writer, request)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client(), Endpoints{
		Hasheous: server.URL + "/hasheous", LibretroDatabase: server.URL + "/db", LibretroThumbnails: server.URL + "/thumbs",
		Wikipedia: server.URL + "/wiki-{lang}", WikimediaUploads: server.URL + "/upload/",
	})
	client.busyWait = time.Millisecond
	return client, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func TestCoverOptionsGatherEverySource(t *testing.T) {
	var uploads string
	client, _ := sourcesClient(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/hasheous/api/v1/Lookup/ByHash/sha1/" + strings.Repeat("a", 40):
			_, _ = writer.Write([]byte(racerMatch(racerLogo, "https://en.wikipedia.org/wiki/Grand_Racer")))
		case "/hasheous/api/v1/images/" + racerLogo:
			_, _ = writer.Write([]byte(jpeg + "hasheous"))
		case racerCover:
			_, _ = writer.Write([]byte(png + "libretro"))
		case "/hasheous/api/v1/MetadataProxy/TheGamesDB/Games/Images":
			_, _ = writer.Write([]byte(`{"data":{"images":{"7":[
				{"type":"fanart","side":"","filename":"fanart/7-1.jpg"},
				{"type":"boxart","side":"back","filename":"boxart/back/7-1.jpg"},
				{"type":"boxart","side":"front","filename":"boxart/front/7-1.jpg"},
				{"type":"boxart","side":"front","filename":"../secret.jpg"}]}}}`))
		case "/hasheous/api/v1/MetadataProxy/TheGamesDB/Images/original/boxart/front/7-1.jpg":
			_, _ = writer.Write([]byte(jpeg + "thegamesdb"))
		case "/hasheous/api/v1/MetadataProxy/ScreenScraper/mediaJeu.php":
			query := request.URL.Query()
			if query.Get("systemeid") == "58" && query.Get("jeuid") == "99" && query.Get("media") == "box-2D(us)" {
				_, _ = writer.Write([]byte(png + "screenscraper"))
				return
			}
			writer.WriteHeader(http.StatusNotFound)
		case "/wiki-en/api/rest_v1/page/summary/Grand_Racer":
			_, _ = writer.Write([]byte(`{"type":"standard","extract":"A racing game.","originalimage":{"source":"` + uploads + `"}}`))
		case "/upload/racer.png":
			_, _ = writer.Write([]byte(png + "wikipedia"))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	uploads = client.endpoints.WikimediaUploads + "racer.png"

	options, err := client.CoverOptions(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("a", 40)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, option := range options {
		got = append(got, option.Source+"/"+option.Region+"="+strings.TrimLeft(string(option.Content[len(option.Content)-len(option.Source):]), "\x00"))
	}
	want := []string{
		"hasheous/=hasheous", "libretro/USA=libretro", "thegamesdb/=thegamesdb", "screenscraper/USA=screenscraper", "wikipedia/=wikipedia",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("options = %v, want %v", got, want)
	}
}

func TestScrapeTakesCoverAndDescriptionFromOtherSources(t *testing.T) {
	client, _ := sourcesClient(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/hasheous/api/v1/Lookup/ByHash/sha1/" + strings.Repeat("a", 40):
			_, _ = writer.Write([]byte(racerMatch("", "https://en.wikipedia.org/wiki/Grand_Racer")))
		case "/hasheous/api/v1/MetadataProxy/TheGamesDB/Games/Images":
			_, _ = writer.Write([]byte(`{"data":{"images":{"7":[{"type":"boxart","side":"front","filename":"boxart/front/7-1.jpg"}]}}}`))
		case "/hasheous/api/v1/MetadataProxy/TheGamesDB/Images/original/boxart/front/7-1.jpg":
			_, _ = writer.Write([]byte(jpeg))
		case "/wiki-en/api/rest_v1/page/summary/Grand_Racer":
			_, _ = writer.Write([]byte(`{"type":"standard","extract":"A racing game."}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	result, err := client.Scrape(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("a", 40)})
	if err != nil || result == nil || string(result.Cover) != jpeg || result.Description != "A racing game." || result.CoverFailed != nil {
		t.Fatalf("result = %+v, %v", result, err)
	}
}

func TestOtherSourcesFollowOnlyTheirOwnLinks(t *testing.T) {
	client, asked := sourcesClient(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/hasheous/api/v1/Lookup/ByHash/sha1/" + strings.Repeat("a", 40):
			// A link elsewhere than Wikipedia is not followed.
			_, _ = writer.Write([]byte(racerMatch("", "https://wiki.example/wiki/Grand_Racer")))
		case "/hasheous/api/v1/MetadataProxy/TheGamesDB/Games/Images":
			_, _ = writer.Write([]byte(`{"data":{"images":{"7":[{"type":"boxart","side":"front","filename":"../../private"}]}}}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	if _, err := client.CoverOptions(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("a", 40)}); err != nil {
		t.Fatal(err)
	}
	for _, path := range asked() {
		if strings.Contains(path, "wiki") || strings.Contains(path, "private") {
			t.Errorf("asked for %s", path)
		}
	}

	// A summary's picture is taken only from Wikipedia's own image store.
	client, _ = sourcesClient(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/hasheous/api/v1/Lookup/ByHash/sha1/" + strings.Repeat("a", 40):
			_, _ = writer.Write([]byte(racerMatch("", "https://en.wikipedia.org/wiki/Grand_Racer")))
		case "/wiki-en/api/rest_v1/page/summary/Grand_Racer":
			_, _ = writer.Write([]byte(`{"type":"standard","originalimage":{"source":"https://images.example/racer.png"}}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	more := client.moreSources(context.Background(), &hasheousMatch{Metadata: []hasheousLink{{Source: "Wikipedia", ID: "https://en.wikipedia.org/wiki/Grand_Racer", Status: "Mapped"}}}, &upstreamErrors{})
	if more.wikipedia == nil || more.wikipedia.image != "" || len(more.covers) != 0 {
		t.Fatalf("more = %+v", more)
	}
}

func TestLibretroOffersTheGamesOtherReleases(t *testing.T) {
	client, _ := sourcesClient(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNotFound) })
	system := libretroSystems["ps2"]
	covers := client.libretroCovers(context.Background(), system, &datEntry{name: "Grand Racer (USA)", region: "USA"})
	var names []string
	for _, cover := range covers {
		names = append(names, cover.url[strings.LastIndexByte(cover.url, '/')+1:])
	}
	want := []string{"Grand%20Racer%20%28USA%29.png", "Grand%20Racer%20%28USA%29%20%28Rev%201%29.png"}
	if !slices.Equal(names, want) {
		t.Fatalf("covers = %v, want %v", names, want)
	}
}

func TestScrapeKeepsLanguagesAndLinks(t *testing.T) {
	client, _ := sourcesClient(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/hasheous/api/v1/Lookup/ByHash/sha1/"+strings.Repeat("a", 40) {
			_, _ = writer.Write([]byte(`{"name":"Grand Racer",
				"signature":{"game":{"languages":{"en":"English","fr":"French","xx":""}}},
				"attributes":[{"attributeName":"VIMMManualId","value":"905"}],
				"metadata":[
					{"source":"Wikipedia","id":"x","status":"Mapped","link":"https://en.wikipedia.org/wiki/Grand_Racer"},
					{"source":"IGDB","id":"1","status":"Mapped","link":"https://www.igdb.com/games/grand-racer"},
					{"source":"MobyGames","id":"","status":"NotMapped","link":""},
					{"source":"TheGamesDb","id":"7","status":"Mapped","link":"javascript:alert(1)"}]}`))
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	})
	result, err := client.Scrape(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("a", 40)})
	if err != nil || result == nil {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if !slices.Equal(result.Languages, []string{"English", "French"}) {
		t.Errorf("languages = %v", result.Languages)
	}
	var links []string
	for _, link := range result.Links {
		links = append(links, link.Source+"="+link.URL)
	}
	want := []string{
		"igdb=https://www.igdb.com/games/grand-racer", "wikipedia=https://en.wikipedia.org/wiki/Grand_Racer", "manual=https://vimm.net/manual/905",
	}
	if !slices.Equal(links, want) {
		t.Errorf("links = %v, want %v", links, want)
	}
}

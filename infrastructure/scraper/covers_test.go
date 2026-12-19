package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcmps/retroxide/application/rom"
)

const ps2DAT = `game (
	name "Grand Racer (USA)"
	region "USA"
	serial "SLUS-20312"
	rom ( name "Grand Racer (USA).iso" size 1 crc AAAAAAAA sha1 AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA serial "SLUS-20312" )
)
game (
	name "Grand Racer (USA) (Rev 1)"
	region "USA"
	serial "SLUS-20312"
	rom ( name "Grand Racer (USA) (Rev 1).iso" size 1 crc BBBBBBBB sha1 BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB )
)
game (
	name "One (USA)"
	serial "SLUS-20313"
	rom ( name "One.iso" size 1 crc CCCCCCCC sha1 CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC )
)
game (
	name "Two (USA)"
	serial "SLUS-20313"
	rom ( name "Two.iso" size 1 crc DDDDDDDD sha1 DDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDDD )
)
`

// coverClient serves ps2DAT, and every other request with respond.
func coverClient(t *testing.T, respond http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/db/redump/Sony - PlayStation 2.dat" {
			_, _ = writer.Write([]byte(ps2DAT))
			return
		}
		respond(writer, request)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.Client(), Endpoints{Hasheous: server.URL + "/hasheous", LibretroDatabase: server.URL + "/db", LibretroThumbnails: server.URL + "/thumbs"})
	client.busyWait = time.Millisecond
	return client
}

const racerCover = "/thumbs/Sony_-_PlayStation_2/master/Named_Boxarts/Grand Racer (USA).png"

func TestDiscsGetLibretroBoxArt(t *testing.T) {
	const linked = "/thumbs/Sony_-_PlayStation_2/master/Named_Boxarts/Shared (USA).png"
	for name, query := range map[string]rom.ScrapeQuery{
		"by hash":   {Platform: "ps2", SHA1: strings.Repeat("a", 40)},
		"by serial": {Platform: "ps2", SHA1: strings.Repeat("0", 40), Serial: "SLUS-20312"},
	} {
		for _, link := range []bool{false, true} {
			client := coverClient(t, func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case request.URL.Path == racerCover && link:
					_, _ = writer.Write([]byte("Shared (USA).png"))
				case request.URL.Path == racerCover, request.URL.Path == linked && link:
					_, _ = writer.Write([]byte(png))
				default:
					writer.WriteHeader(http.StatusNotFound)
				}
			})
			result, err := client.Scrape(context.Background(), query)
			if err != nil || result == nil || string(result.Cover) != png || result.Title != "Grand Racer" || result.Region != "USA" || result.CoverFailed != nil {
				t.Errorf("%s, linked %t = %+v, %v", name, link, result, err)
			}
		}
	}
}

func TestSerialFindsTheKnownDumpOnHasheous(t *testing.T) {
	client := coverClient(t, func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/hasheous/api/v1/Lookup/ByHash/sha1/" + strings.Repeat("a", 40):
			_, _ = writer.Write([]byte(`{"name":"Grand Racer","publisher":{"name":"Maker"},"attributes":[{"attributeName":"Logo","value":"3F4AAFC1FCC6DF51F8E9E81CA08AE2583AA6688F"}]}`))
		case "/hasheous/api/v1/images/3F4AAFC1FCC6DF51F8E9E81CA08AE2583AA6688F":
			_, _ = writer.Write([]byte(jpeg))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	result, err := client.Scrape(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("0", 40), Serial: "SLUS-20312"})
	if err != nil || result == nil || result.Publisher != "Maker" || string(result.Cover) != jpeg {
		t.Fatalf("result = %+v, %v", result, err)
	}
	// Two different games share this serial, so neither is taken.
	if result, err := client.Scrape(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("0", 40), Serial: "SLUS-20313"}); err != nil || result != nil {
		t.Fatalf("shared serial = %+v, %v", result, err)
	}
}

func TestBusyServicesAreAskedAgain(t *testing.T) {
	for _, test := range []struct {
		busy  int32
		cover bool
	}{{2, true}, {1000, false}} {
		var requests atomic.Int32
		client := coverClient(t, func(writer http.ResponseWriter, request *http.Request) {
			switch {
			case request.URL.Path != racerCover:
				writer.WriteHeader(http.StatusNotFound)
			case requests.Add(1) <= test.busy:
				writer.WriteHeader(http.StatusTooManyRequests)
			default:
				_, _ = writer.Write([]byte(png))
			}
		})
		result, err := client.Scrape(context.Background(), rom.ScrapeQuery{Platform: "ps2", SHA1: strings.Repeat("a", 40)})
		if err != nil || result == nil || (len(result.Cover) > 0) != test.cover || (result.CoverFailed == nil) != test.cover {
			t.Errorf("busy %d times = %+v, %v", test.busy, result, err)
		}
		if got := requests.Load(); got > busyRetries+1 {
			t.Errorf("asked %d times", got)
		}
	}
}

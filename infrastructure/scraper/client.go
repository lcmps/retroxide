package scraper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

const (
	SourceHasheous      = rom.CoverSourceHasheous
	SourceLibretro      = rom.CoverSourceLibretro
	SourceTheGamesDB    = rom.CoverSourceTheGamesDB
	SourceScreenScraper = rom.CoverSourceScreenScraper
	SourceWikipedia     = rom.CoverSourceWikipedia

	maxJSONBytes  = 4 << 20
	maxImageBytes = 10 << 20
	maxDATBytes   = 32 << 20
	userAgent     = "retroxide-scraper/1.0"
)

type Endpoints struct {
	Hasheous           string
	LibretroDatabase   string
	LibretroThumbnails string
	// Wikipedia is the address of a Wikipedia edition, with {lang} for its language code.
	Wikipedia string
	// WikimediaUploads is where Wikipedia's images are kept; covers are taken only from there.
	WikimediaUploads string
}

func DefaultEndpoints() Endpoints {
	return Endpoints{
		Hasheous:           "https://hasheous.org",
		LibretroDatabase:   "https://raw.githubusercontent.com/libretro/libretro-database/master/metadat",
		LibretroThumbnails: "https://raw.githubusercontent.com/libretro-thumbnails",
		Wikipedia:          "https://{lang}.wikipedia.org",
		WikimediaUploads:   "https://upload.wikimedia.org/",
	}
}

type libretroSystem struct {
	database   string
	thumbnails string
}

// genreDatabase is the system's genre database, which libretro keeps beside its name databases
// under the system's name alone ("genre/Nintendo - Game Boy").
func (system libretroSystem) genreDatabase() string {
	return "genre/" + system.database[strings.IndexByte(system.database, '/')+1:]
}

// libretroSystems maps platform keys to libretro's database and thumbnail repository names.
var libretroSystems = func() map[string]libretroSystem {
	databases := map[string]string{
		"nes":       "no-intro/Nintendo - Nintendo Entertainment System",
		"fds":       "no-intro/Nintendo - Family Computer Disk System",
		"snes":      "no-intro/Nintendo - Super Nintendo Entertainment System",
		"gb":        "no-intro/Nintendo - Game Boy",
		"gbc":       "no-intro/Nintendo - Game Boy Color",
		"gba":       "no-intro/Nintendo - Game Boy Advance",
		"n64":       "no-intro/Nintendo - Nintendo 64",
		"nds":       "no-intro/Nintendo - Nintendo DS",
		"vb":        "no-intro/Nintendo - Virtual Boy",
		"pokemini":  "no-intro/Nintendo - Pokemon Mini",
		"sg1000":    "no-intro/Sega - SG-1000",
		"sms":       "no-intro/Sega - Master System - Mark III",
		"gg":        "no-intro/Sega - Game Gear",
		"genesis":   "no-intro/Sega - Mega Drive - Genesis",
		"32x":       "no-intro/Sega - 32X",
		"psx":       "redump/Sony - PlayStation",
		"ps2":       "redump/Sony - PlayStation 2",
		"psp":       "redump/Sony - PlayStation Portable",
		"saturn":    "redump/Sega - Saturn",
		"segacd":    "redump/Sega - Mega-CD - Sega CD",
		"dreamcast": "redump/Sega - Dreamcast",
		"pcecd":     "redump/NEC - PC Engine CD - TurboGrafx-CD",
		"gc":        "redump/Nintendo - GameCube",
		"wii":       "redump/Nintendo - Wii",
		"3do":       "redump/The 3DO Company - 3DO",
		"xbox":      "redump/Microsoft - Xbox",
		"xbox360":   "redump/Microsoft - Xbox 360",
		"pce":       "no-intro/NEC - PC Engine - TurboGrafx 16",
		"ngp":       "no-intro/SNK - Neo Geo Pocket",
		"ngpc":      "no-intro/SNK - Neo Geo Pocket Color",
		"ws":        "no-intro/Bandai - WonderSwan",
		"wsc":       "no-intro/Bandai - WonderSwan Color",
		"a2600":     "no-intro/Atari - 2600",
		"a7800":     "no-intro/Atari - 7800",
		"lynx":      "no-intro/Atari - Lynx",
		"jaguar":    "no-intro/Atari - Jaguar",
		"coleco":    "no-intro/Coleco - ColecoVision",
		"vectrex":   "no-intro/GCE - Vectrex",
		"intv":      "no-intro/Mattel - Intellivision",
	}
	systems := make(map[string]libretroSystem, len(databases))
	for key, database := range databases {
		// Thumbnail repositories use the database's system name with spaces as underscores.
		name := database[strings.IndexByte(database, '/')+1:]
		systems[key] = libretroSystem{database: database, thumbnails: strings.ReplaceAll(name, " ", "_")}
	}
	return systems
}()

var (
	hasheousImageID  = regexp.MustCompile(`^[A-Fa-f0-9]{16,128}$`)
	datCRC           = regexp.MustCompile(`\bcrc ([0-9A-Fa-f]{8})\b`)
	datSHA1          = regexp.MustCompile(`\bsha1 ([0-9A-Fa-f]{40})\b`)
	thumbnailUnsafe  = strings.NewReplacer("&", "_", "*", "_", "/", "_", ":", "_", "`", "_", "<", "_", ">", "_", "?", "_", "\\", "_", "|", "_")
	errUpstreamNoHit = errors.New("not found upstream")
)

// Client scrapes keyless sources: Hasheous for hash matching and metadata, libretro for canonical names and images.
type Client struct {
	http      *http.Client
	endpoints Endpoints

	// diskCache, when set, keeps downloaded databases between restarts.
	diskCache *datDiskCache
	// idleAfter is how long a parsed database stays in memory unused.
	idleAfter time.Duration
	// busyWait is how long to wait at first when a service asks for fewer requests without
	// saying for how long; it doubles each time.
	busyWait time.Duration

	mu       sync.Mutex
	datCache map[string]*cachedIndex
	datLoads map[string]*datLoad
}

// cachedIndex is a parsed database in memory, dropped once idle.
type cachedIndex struct {
	index *datIndex
	idle  *time.Timer
}

// defaultIdleAfter keeps a database in memory through a burst of scrapes (a batch of uploads)
// without holding every system's database forever: nine systems take about 30 MB.
const defaultIdleAfter = 15 * time.Minute

// datLoad is an in-flight database download that concurrent lookups for the same system share.
type datLoad struct {
	done  chan struct{}
	index *datIndex
	err   error
}

var _ rom.Scraper = (*Client)(nil)

func NewClient(httpClient *http.Client, endpoints Endpoints) *Client {
	return &Client{
		http: httpClient, endpoints: endpoints, idleAfter: defaultIdleAfter, busyWait: defaultBusyWait,
		datCache: make(map[string]*cachedIndex), datLoads: make(map[string]*datLoad),
	}
}

// CacheDatabasesIn keeps downloaded libretro databases in dir, so a restart reads them from
// disk instead of downloading them again. Copies younger than maxAge are used as they are; older
// ones are revalidated with the server, and used anyway when it cannot be reached.
func (client *Client) CacheDatabasesIn(dir string, maxAge time.Duration) *Client {
	client.diskCache = &datDiskCache{dir: dir, maxAge: maxAge}
	return client
}

// Scrape looks the ROM up by hash and gathers its metadata and images. Requests that do not
// depend on each other run concurrently: the system's libretro databases download while Hasheous
// is asked, and the cover, title screen, screenshot, and genre are fetched together.
func (client *Client) Scrape(ctx context.Context, query rom.ScrapeQuery) (*rom.ScrapeResult, error) {
	result := &rom.ScrapeResult{}
	matched := false
	var failures upstreamErrors
	var background sync.WaitGroup
	defer background.Wait()

	// Start the databases of the platform guessed from the extension. Lookups below join these
	// downloads (or read their cache); a failure here resurfaces from the lookup that needs it.
	if system, ok := libretroSystems[query.Platform]; ok {
		background.Go(func() { _, _ = client.datIndex(ctx, system.database, false) })
		if query.CRC32 != "" {
			background.Go(func() { _, _ = client.datIndex(ctx, system.genreDatabase(), true) })
		}
	}

	found := client.identify(ctx, query, &failures)
	match, entry, system := found.match, found.entry, found.system
	hasheousCover := ""
	if match != nil {
		matched = true
		result.Source = SourceHasheous
		result.Title = match.Name
		result.Description = match.attribute("AIDescription")
		if match.Publisher != nil {
			result.Publisher = match.Publisher.Name
		}
		if match.Signature != nil && match.Signature.Game != nil {
			result.ReleaseYear = match.Signature.Game.Year
			result.Languages = languageNames(match.Signature.Game.Languages)
		}
		result.Links = gameLinks(match)
		if match.Platform != nil {
			result.Platform = romdomain.PlatformKeyForName(match.Platform.Name)
		}
		hasheousCover = client.hasheousCoverURL(match)
	}
	known := found.known
	if entry != nil {
		matched = true
		if result.Source == "" {
			result.Source = SourceLibretro
			result.Title = canonicalTitle(entry.name)
		}
		result.Region = entry.region
	}

	var fetches sync.WaitGroup
	fetch := func(target *[]byte, url string) {
		fetches.Go(func() {
			if content, err := client.fetchImage(ctx, url); err == nil {
				*target = content
			} else if !errors.Is(err, errUpstreamNoHit) {
				failures.add(err)
			}
		})
	}
	if hasheousCover != "" {
		fetch(&result.Cover, hasheousCover)
	}
	if entry != nil {
		fetch(&result.TitleScreen, client.thumbnailURL(system, "Named_Titles", entry.name))
		fetch(&result.Screenshot, client.thumbnailURL(system, "Named_Snaps", entry.name))
		// Box art stands in for the Hasheous cover, so it is fetched up front only without one.
		if hasheousCover == "" {
			fetch(&result.Cover, client.thumbnailURL(system, "Named_Boxarts", entry.name))
		}
	}
	// Genres come from a separate database keyed by CRC. They only add to a match, and a
	// failure to read them does not fail the scrape.
	if known && matched && query.CRC32 != "" {
		fetches.Go(func() {
			if index, err := client.datIndex(ctx, system.genreDatabase(), true); err == nil {
				if genre, ok := index.byCRC[strings.ToUpper(query.CRC32)]; ok {
					result.Genre = genre.genre
				}
			}
		})
	}
	fetches.Wait()
	if entry != nil && hasheousCover != "" && len(result.Cover) == 0 {
		fetch(&result.Cover, client.thumbnailURL(system, "Named_Boxarts", entry.name))
		fetches.Wait()
	}

	// Neither Hasheous nor libretro had a cover, or a description: the other databases Hasheous
	// links the game to may.
	if match != nil && (len(result.Cover) == 0 || result.Description == "") {
		more := client.moreSources(ctx, match, &failures)
		if result.Description == "" && more.wikipedia != nil {
			result.Description = more.wikipedia.extract
		}
		for _, cover := range more.covers {
			if len(result.Cover) > 0 {
				break
			}
			if content, err := client.fetchImage(ctx, cover.url); err == nil {
				result.Cover = content
			} else if !errors.Is(err, errUpstreamNoHit) {
				failures.add(err)
			}
		}
	}

	if !matched {
		if errs := failures.all(); len(errs) > 0 {
			return nil, fault.UpstreamUnavailable("metadata services are unavailable, try again later", errors.Join(errs...))
		}
		return nil, nil
	}
	if errs := failures.all(); len(result.Cover) == 0 && len(errs) > 0 {
		result.CoverFailed = errors.Join(errs...)
	}
	return result, nil
}

// upstreamErrors collects failures from concurrent requests.
type upstreamErrors struct {
	mu     sync.Mutex
	errors []error
}

func (failures *upstreamErrors) add(err error) {
	failures.mu.Lock()
	defer failures.mu.Unlock()
	failures.errors = append(failures.errors, err)
}

func (failures *upstreamErrors) all() []error {
	failures.mu.Lock()
	defer failures.mu.Unlock()
	return failures.errors
}

type hasheousMatch struct {
	Name     string `json:"name"`
	Platform *struct {
		Name string `json:"name"`
		// Metadata names the platform in the other databases, such as ScreenScraper's system.
		Metadata []hasheousLink `json:"metadata"`
	} `json:"platform"`
	// Metadata names the game in the other databases Hasheous links it to.
	Metadata  []hasheousLink `json:"metadata"`
	Publisher *struct {
		Name string `json:"name"`
	} `json:"publisher"`
	Signature *struct {
		Game *struct {
			Year string `json:"year"`
			// Languages maps language codes to their English names.
			Languages map[string]string `json:"languages"`
		} `json:"game"`
	} `json:"signature"`
	Attributes []struct {
		AttributeName string          `json:"attributeName"`
		Value         json.RawMessage `json:"value"`
	} `json:"attributes"`
}

// hasheousLink is a game's or platform's entry in another database, as Hasheous links them.
type hasheousLink struct {
	Source string `json:"source"`
	ID     string `json:"id"`
	Status string `json:"status"`
	// Link is the game's page in that database.
	Link string `json:"link"`
}

// linkedID is the ID source gives the game or platform in links, or "" when none is linked.
func linkedID(links []hasheousLink, source string) string {
	for _, link := range links {
		if strings.EqualFold(link.Source, source) && link.Status == "Mapped" {
			return strings.TrimSpace(link.ID)
		}
	}
	return ""
}

func (match *hasheousMatch) attribute(name string) string {
	for _, attribute := range match.Attributes {
		var value string
		if attribute.AttributeName == name && json.Unmarshal(attribute.Value, &value) == nil {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func (client *Client) lookupHasheous(ctx context.Context, query rom.ScrapeQuery) (*hasheousMatch, error) {
	for _, lookup := range []struct{ kind, value string }{{"sha1", query.SHA1}, {"crc", query.CRC32}, {"md5", query.MD5}} {
		if lookup.value == "" {
			continue
		}
		body, err := client.get(ctx, client.endpoints.Hasheous+"/api/v1/Lookup/ByHash/"+lookup.kind+"/"+url.PathEscape(strings.ToLower(lookup.value)), maxJSONBytes)
		if errors.Is(err, errUpstreamNoHit) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var match hasheousMatch
		if err := json.Unmarshal(body, &match); err != nil {
			return nil, fmt.Errorf("decoding hasheous response: %w", err)
		}
		if strings.TrimSpace(match.Name) == "" {
			continue
		}
		return &match, nil
	}
	return nil, nil
}

type datEntry struct {
	name   string
	region string
	genre  string
	serial string
	// sha1 is that of the game's first file.
	sha1 string
}

type datIndex struct {
	bySHA1 map[string]datEntry
	byCRC  map[string]datEntry
	// bySerial finds a disc's game by rom.SerialKey of its serial. A serial of games with
	// different titles has an entry without a name.
	bySerial map[string]datEntry
	// byTitle lists a game's releases (one per region or revision) by their canonical title.
	byTitle map[string][]datEntry
}

// lookupSerial finds the game a disc's serial belongs to; nil when that is not one title.
func (client *Client) lookupSerial(ctx context.Context, system libretroSystem, serial string) (*datEntry, error) {
	index, err := client.datIndex(ctx, system.database, false)
	if err != nil {
		return nil, err
	}
	if entry, ok := index.bySerial[romdomain.SerialKey(serial)]; ok && entry.name != "" {
		return &entry, nil
	}
	return nil, nil
}

func (client *Client) lookupLibretro(ctx context.Context, system libretroSystem, query rom.ScrapeQuery) (*datEntry, error) {
	index, err := client.datIndex(ctx, system.database, false)
	if err != nil {
		return nil, err
	}
	if entry, ok := index.bySHA1[strings.ToUpper(query.SHA1)]; ok && query.SHA1 != "" {
		return &entry, nil
	}
	if entry, ok := index.byCRC[strings.ToUpper(query.CRC32)]; ok && query.CRC32 != "" {
		return &entry, nil
	}
	return nil, nil
}

// datIndex returns the parsed libretro database, downloading it at most once at a time per
// database. The lock only guards the maps, so lookups for other databases, and cache hits, never
// wait on a download; failed downloads are not cached and are retried by the next caller. An
// optional database that does not exist upstream is cached as empty.
func (client *Client) datIndex(ctx context.Context, database string, optional bool) (*datIndex, error) {
	key := database
	client.mu.Lock()
	if cached, ok := client.datCache[key]; ok {
		cached.idle.Reset(client.idleAfter)
		client.mu.Unlock()
		return cached.index, nil
	}
	load, inFlight := client.datLoads[key]
	if !inFlight {
		load = &datLoad{done: make(chan struct{})}
		client.datLoads[key] = load
	}
	client.mu.Unlock()

	if !inFlight {
		load.index, load.err = client.loadDAT(ctx, database, optional)
		client.mu.Lock()
		if load.err == nil {
			cached := &cachedIndex{index: load.index}
			cached.idle = time.AfterFunc(client.idleAfter, func() { client.forget(key, cached) })
			client.datCache[key] = cached
		}
		delete(client.datLoads, key)
		client.mu.Unlock()
		close(load.done)
	}

	select {
	case <-load.done:
		return load.index, load.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// forget drops a parsed database from memory, unless it was replaced since.
func (client *Client) forget(key string, cached *cachedIndex) {
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.datCache[key] == cached {
		delete(client.datCache, key)
	}
}

// loadDAT reads a database from the disk cache when it is fresh, and otherwise downloads it,
// asking the server only whether a stale cached copy changed.
func (client *Client) loadDAT(ctx context.Context, database string, optional bool) (*datIndex, error) {
	cache := client.diskCache
	if cache == nil {
		return client.downloadDAT(ctx, database, optional)
	}
	cached := cache.lookup(database)
	if cached.fresh {
		if index, err := cached.read(); err == nil {
			return index, nil
		}
	}
	body, etag, err := client.getConditional(ctx, client.endpoints.LibretroDatabase+"/"+escapePath(database)+".dat", cached.etag, maxDATBytes)
	switch {
	case errors.Is(err, errNotModified):
		cache.touch(database)
		if index, readErr := cached.read(); readErr == nil {
			return index, nil
		}
		// The copy vanished meanwhile; download it outright.
		return client.downloadDAT(ctx, database, optional)
	case optional && errors.Is(err, errUpstreamNoHit):
		cache.storeMissing(database)
		return emptyDATIndex(), nil
	case err != nil:
		if cached.exists {
			if index, readErr := cached.read(); readErr == nil {
				return index, nil // stale, but better than nothing while offline
			}
		}
		return nil, fmt.Errorf("downloading libretro database %q: %w", database, err)
	}
	index, err := parseDAT(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	cache.store(database, body, etag)
	return index, nil
}

func emptyDATIndex() *datIndex {
	return &datIndex{bySHA1: map[string]datEntry{}, byCRC: map[string]datEntry{}, bySerial: map[string]datEntry{}, byTitle: map[string][]datEntry{}}
}

func (client *Client) downloadDAT(ctx context.Context, database string, optional bool) (*datIndex, error) {
	body, err := client.get(ctx, client.endpoints.LibretroDatabase+"/"+escapePath(database)+".dat", maxDATBytes)
	if optional && errors.Is(err, errUpstreamNoHit) {
		return emptyDATIndex(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("downloading libretro database %q: %w", database, err)
	}
	return parseDAT(bytes.NewReader(body))
}

// parseDAT reads clrmamepro DAT files, mapping each ROM's SHA1 and CRC to its game. Genre
// databases name games in a comment instead of a name.
func parseDAT(reader io.Reader) (*datIndex, error) {
	index := emptyDATIndex()
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	var current datEntry
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "game ("):
			current = datEntry{}
		case strings.HasPrefix(line, "name "):
			current.name = datString(strings.TrimPrefix(line, "name "))
		case strings.HasPrefix(line, "comment ") && current.name == "":
			current.name = datString(strings.TrimPrefix(line, "comment "))
		case strings.HasPrefix(line, "region "):
			current.region = datString(strings.TrimPrefix(line, "region "))
		case strings.HasPrefix(line, "genre "):
			current.genre = datString(strings.TrimPrefix(line, "genre "))
		case strings.HasPrefix(line, "serial "):
			current.serial = datString(strings.TrimPrefix(line, "serial "))
		case strings.HasPrefix(line, "rom (") && current.name != "":
			if match := datSHA1.FindStringSubmatch(line); match != nil {
				if key := romdomain.SerialKey(current.serial); key != "" && current.sha1 == "" {
					current.sha1 = strings.ToLower(match[1])
					if other, taken := index.bySerial[key]; !taken {
						index.bySerial[key] = current
					} else if canonicalTitle(other.name) != canonicalTitle(current.name) {
						index.bySerial[key] = datEntry{}
					}
				}
				if _, listed := index.bySHA1[strings.ToUpper(match[1])]; !listed {
					title := canonicalTitle(current.name)
					if releases := index.byTitle[title]; len(releases) == 0 || releases[len(releases)-1].name != current.name {
						index.byTitle[title] = append(releases, current)
					}
				}
				index.bySHA1[strings.ToUpper(match[1])] = current
			}
			if match := datCRC.FindStringSubmatch(line); match != nil {
				if _, exists := index.byCRC[strings.ToUpper(match[1])]; !exists {
					index.byCRC[strings.ToUpper(match[1])] = current
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading libretro database: %w", err)
	}
	return index, nil
}

func datString(raw string) string {
	if value, err := strconv.Unquote(raw); err == nil {
		return value
	}
	return strings.Trim(raw, `"`)
}

func canonicalTitle(name string) string {
	if index := strings.Index(name, " ("); index > 0 {
		return strings.TrimSpace(name[:index])
	}
	return name
}

func (client *Client) thumbnailURL(system libretroSystem, kind, gameName string) string {
	return client.endpoints.LibretroThumbnails + "/" + system.thumbnails + "/master/" + kind + "/" + url.PathEscape(thumbnailUnsafe.Replace(gameName)) + ".png"
}

func escapePath(path string) string {
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// maxLinkBytes is more than any link to an image is long, and less than any image.
const maxLinkBytes = 300

func (client *Client) fetchImage(ctx context.Context, target string) ([]byte, error) {
	body, err := client.get(ctx, target, maxImageBytes)
	if err != nil {
		return nil, err
	}
	// libretro keeps images several games share once, as links, which arrive as the name of the
	// file they point to.
	if name := strings.TrimSpace(string(body[:min(len(body), maxLinkBytes)])); len(body) < maxLinkBytes && strings.HasSuffix(name, ".png") && !strings.ContainsAny(name, "/\\\n") {
		if body, err = client.get(ctx, target[:strings.LastIndexByte(target, '/')+1]+url.PathEscape(name), maxImageBytes); err != nil {
			return nil, err
		}
	}
	switch http.DetectContentType(body) {
	case "image/png", "image/jpeg", "image/webp":
		return body, nil
	default:
		return nil, errUpstreamNoHit
	}
}

const (
	defaultBusyWait = 2 * time.Second
	// maxBusyWait is the longest wait before asking a busy service again, and busyRetries how
	// often it is asked again. A job that still fails is retried later.
	maxBusyWait = 15 * time.Second
	busyRetries = 3
)

// do sends request, waiting and asking again when the service answers that there were too many.
func (client *Client) do(request *http.Request) (*http.Response, error) {
	wait := client.busyWait
	for attempt := 0; ; attempt++ {
		response, err := client.http.Do(request)
		if err != nil || response.StatusCode != http.StatusTooManyRequests || attempt == busyRetries {
			return response, err
		}
		response.Body.Close()
		pause := wait
		if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds >= 0 {
			pause = time.Duration(min(seconds, int(maxBusyWait/time.Second))) * time.Second
		}
		select {
		case <-time.After(pause):
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
		wait = min(wait*2, maxBusyWait)
	}
}

// errNotModified reports that a conditional request found the cached copy current.
var errNotModified = errors.New("not modified")

// getConditional fetches target unless it still has etag, returning its body and new ETag.
func (client *Client) getConditional(ctx context.Context, target, etag string, limit int64) ([]byte, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	request.Header.Set("User-Agent", userAgent)
	if etag != "" {
		request.Header.Set("If-None-Match", etag)
	}
	response, err := client.do(request)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotModified:
		return nil, "", errNotModified
	case http.StatusNotFound:
		return nil, "", errUpstreamNoHit
	case http.StatusOK:
	default:
		return nil, "", fmt.Errorf("GET %s: unexpected status %d", target, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > limit {
		return nil, "", fmt.Errorf("GET %s: response exceeds %d bytes", target, limit)
	}
	return body, response.Header.Get("ETag"), nil
}

func (client *Client) get(ctx context.Context, target string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", userAgent)
	response, err := client.do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, errUpstreamNoHit
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: unexpected status %d", target, response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", target, limit)
	}
	return body, nil
}

// ErrNoDatabase reports that libretro has no such database.
var ErrNoDatabase = errors.New("libretro has no such database")

// Database returns the path of libretro's database name (such as "no-intro/Nintendo - Game
// Boy") in the disk cache, downloading it when missing or stale. With revalidate, even a fresh
// copy is checked with the server. A stale copy is used when the server cannot be reached.
func (client *Client) Database(ctx context.Context, name string, revalidate bool) (string, error) {
	cache := client.diskCache
	if cache == nil {
		return "", errors.New("libretro databases are not cached on disk")
	}
	cached := cache.lookup(name)
	if cached.missing && !revalidate {
		return "", ErrNoDatabase
	}
	if cached.exists && cached.fresh && !revalidate {
		return cached.path, nil
	}
	body, etag, err := client.getConditional(ctx, client.endpoints.LibretroDatabase+"/"+escapePath(name)+".dat", cached.etag, maxDATBytes)
	switch {
	case errors.Is(err, errNotModified):
		cache.touch(name)
		return cached.path, nil
	case errors.Is(err, errUpstreamNoHit):
		cache.storeMissing(name)
		return "", ErrNoDatabase
	case err != nil:
		if cached.exists {
			return cached.path, nil
		}
		return "", fmt.Errorf("downloading libretro database %q: %w", name, err)
	}
	cache.store(name, body, etag)
	if _, err := os.Stat(cached.path); err != nil {
		return "", fmt.Errorf("caching libretro database %q: %w", name, err)
	}
	// The scraper reads the new copy next time it loads this database.
	client.mu.Lock()
	delete(client.datCache, name)
	client.mu.Unlock()
	return cached.path, nil
}

package scraper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// identification is what the hash lookups found of a ROM.
type identification struct {
	// match is Hasheous's game, nil when Hasheous does not know the ROM.
	match *hasheousMatch
	// entry is the game in libretro's database, nil when it is not there.
	entry *datEntry
	// system is libretro's system for the ROM's platform; known reports whether there is one.
	system libretroSystem
	known  bool
}

// identify looks the ROM up by hash on Hasheous and in libretro's databases. Failures are added
// to failures; what could be found is returned all the same.
func (client *Client) identify(ctx context.Context, query rom.ScrapeQuery, failures *upstreamErrors) identification {
	match, err := client.lookupHasheous(ctx, query)
	// A disc no database has the hashes of, such as a translation, is looked up as the known
	// dump its serial belongs to.
	var entry *datEntry
	if system, ok := libretroSystems[query.Platform]; ok && match == nil && err == nil && query.Serial != "" {
		var known *datEntry
		if known, err = client.lookupLibretro(ctx, system, query); err == nil && known == nil {
			if known, err = client.lookupSerial(ctx, system, query.Serial); known != nil {
				entry = known
				match, err = client.lookupHasheous(ctx, rom.ScrapeQuery{SHA1: known.sha1})
			}
		}
	}
	if err != nil {
		failures.add(err)
		match = nil
	}

	// A hash match names the actual system, which beats a platform guessed from the extension.
	platform := query.Platform
	if match != nil && match.Platform != nil {
		if key := romdomain.PlatformKeyForName(match.Platform.Name); key != "" {
			platform = key
		}
	}
	system, known := libretroSystems[platform]
	if known && entry == nil {
		if entry, err = client.lookupLibretro(ctx, system, query); err != nil {
			failures.add(err)
		}
	} else if platform != query.Platform {
		entry = nil // the serial's game is of another system than the one to take images from
	}
	return identification{match: match, entry: entry, system: system, known: known}
}

// hasheousCoverURL is the address of the cover Hasheous keeps for match, or "" without one.
func (client *Client) hasheousCoverURL(match *hasheousMatch) string {
	if imageID := match.attribute("Logo"); hasheousImageID.MatchString(imageID) {
		return client.endpoints.Hasheous + "/api/v1/images/" + imageID
	}
	return ""
}

// coverCandidate is the address of a cover a source may have.
type coverCandidate struct {
	source string
	region string
	url    string
}

// otherSources is what the databases Hasheous links a game to hold of it.
type otherSources struct {
	// covers are the covers to try, the most likely first.
	covers    []coverCandidate
	wikipedia *wikipediaSummary
}

// screenScraperRegions are the regions whose box art ScreenScraper is asked for, the most
// widely sold first, with the names they are shown by.
var screenScraperRegions = []struct{ code, name string }{
	{"wor", "World"}, {"us", "USA"}, {"eu", "Europe"}, {"jp", "Japan"}, {"br", "Brazil"},
}

var (
	numericID         = regexp.MustCompile(`^[0-9]{1,12}$`)
	theGamesDBFile    = regexp.MustCompile(`^[A-Za-z0-9_-]+(/[A-Za-z0-9_.-]+)*$`)
	wikipediaArticle  = regexp.MustCompile(`^https://([a-z][a-z-]{1,11})\.wikipedia\.org/wiki/([^?#/]+)$`)
	wikipediaLanguage = "{lang}"
)

// moreSources asks the databases Hasheous links match to for covers and a description:
// TheGamesDB and ScreenScraper through Hasheous, which needs no account, and Wikipedia.
func (client *Client) moreSources(ctx context.Context, match *hasheousMatch, failures *upstreamErrors) otherSources {
	var more otherSources
	var theGamesDB []coverCandidate
	var lookups sync.WaitGroup
	if id := linkedID(match.Metadata, "TheGamesDb"); numericID.MatchString(id) {
		lookups.Go(func() {
			covers, err := client.theGamesDBCovers(ctx, id)
			if err != nil && !errors.Is(err, errUpstreamNoHit) {
				failures.add(err)
			}
			theGamesDB = covers
		})
	}
	if article := linkedID(match.Metadata, "Wikipedia"); article != "" {
		lookups.Go(func() {
			summary, err := client.wikipediaSummary(ctx, article)
			if err != nil && !errors.Is(err, errUpstreamNoHit) {
				failures.add(err)
			}
			more.wikipedia = summary
		})
	}
	lookups.Wait()

	more.covers = append(more.covers, theGamesDB...)
	if game := linkedID(match.Metadata, "ScreenScraper"); numericID.MatchString(game) && match.Platform != nil {
		if system := linkedID(match.Platform.Metadata, "ScreenScraper"); numericID.MatchString(system) {
			for _, region := range screenScraperRegions {
				more.covers = append(more.covers, coverCandidate{
					source: SourceScreenScraper, region: region.name,
					url: client.endpoints.Hasheous + "/api/v1/MetadataProxy/ScreenScraper/mediaJeu.php?systemeid=" + system +
						"&jeuid=" + game + "&media=" + url.QueryEscape("box-2D("+region.code+")"),
				})
			}
		}
	}
	if more.wikipedia != nil && more.wikipedia.image != "" {
		more.covers = append(more.covers, coverCandidate{source: SourceWikipedia, url: more.wikipedia.image})
	}
	return more
}

// theGamesDBCovers lists the front box art TheGamesDB has of a game, as Hasheous relays it.
func (client *Client) theGamesDBCovers(ctx context.Context, gameID string) ([]coverCandidate, error) {
	body, err := client.get(ctx, client.endpoints.Hasheous+"/api/v1/MetadataProxy/TheGamesDB/Games/Images?id="+gameID, maxJSONBytes)
	if err != nil {
		return nil, err
	}
	var response struct {
		Data struct {
			Images map[string][]struct {
				Type     string `json:"type"`
				Side     string `json:"side"`
				Filename string `json:"filename"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("decoding TheGamesDB images: %w", err)
	}
	var covers []coverCandidate
	for _, image := range response.Data.Images[gameID] {
		if image.Type == "boxart" && image.Side == "front" && theGamesDBFile.MatchString(image.Filename) && !strings.Contains(image.Filename, "..") {
			covers = append(covers, coverCandidate{
				source: SourceTheGamesDB,
				url:    client.endpoints.Hasheous + "/api/v1/MetadataProxy/TheGamesDB/Images/original/" + image.Filename,
			})
		}
	}
	return covers, nil
}

// wikipediaSummary is the start of a game's Wikipedia article.
type wikipediaSummary struct {
	// extract is the article's opening, as plain text.
	extract string
	// image is the address of the article's main picture, usually the cover; "" without one.
	image string
}

// wikipediaSummary reads the summary of the Wikipedia article at the address Hasheous links.
// Any other address, or a page that is not an article, gives nil.
func (client *Client) wikipediaSummary(ctx context.Context, article string) (*wikipediaSummary, error) {
	parts := wikipediaArticle.FindStringSubmatch(article)
	if parts == nil || strings.Contains(parts[2], "..") {
		return nil, nil
	}
	base := strings.ReplaceAll(client.endpoints.Wikipedia, wikipediaLanguage, parts[1])
	body, err := client.get(ctx, base+"/api/rest_v1/page/summary/"+parts[2], maxJSONBytes)
	if err != nil {
		return nil, err
	}
	var page struct {
		Type          string `json:"type"`
		Extract       string `json:"extract"`
		OriginalImage *struct {
			Source string `json:"source"`
		} `json:"originalimage"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decoding Wikipedia summary: %w", err)
	}
	if page.Type != "standard" {
		return nil, nil
	}
	summary := &wikipediaSummary{extract: strings.TrimSpace(page.Extract)}
	if page.OriginalImage != nil && strings.HasPrefix(page.OriginalImage.Source, client.endpoints.WikimediaUploads) {
		summary.image = page.OriginalImage.Source
	}
	return summary, nil
}

// maxRegionCovers bounds how many of the game's other releases libretro is asked for box art of.
const maxRegionCovers = 6

// unreleased marks dumps that were never sold, whose box art libretro seldom has.
var unreleased = regexp.MustCompile(`\((?:[^)]*\b)?(?:Beta|Proto|Demo|Sample|Kiosk|Debug|Pirate|Unl)\b`)

// libretroCovers are the box art libretro may have of entry and of the game's other releases.
func (client *Client) libretroCovers(ctx context.Context, system libretroSystem, entry *datEntry) []coverCandidate {
	covers := []coverCandidate{{source: SourceLibretro, region: entry.region, url: client.thumbnailURL(system, "Named_Boxarts", entry.name)}}
	index, err := client.datIndex(ctx, system.database, false)
	if err != nil {
		return covers
	}
	seen := map[string]bool{entry.name: true}
	for _, release := range index.byTitle[canonicalTitle(entry.name)] {
		if seen[release.name] || unreleased.MatchString(release.name) || len(covers) > maxRegionCovers {
			continue
		}
		seen[release.name] = true
		covers = append(covers, coverCandidate{source: SourceLibretro, region: release.region, url: client.thumbnailURL(system, "Named_Boxarts", release.name)})
	}
	return covers
}

// coverFetches bounds how many covers are downloaded at once while listing them.
const coverFetches = 6

// CoverOptions downloads every cover the sources have of the ROM, in the order a scrape would
// pick them: Hasheous's, libretro's of each release, then TheGamesDB's, ScreenScraper's of each
// region, and Wikipedia's. It returns none, without an error, when no source knows the ROM.
func (client *Client) CoverOptions(ctx context.Context, query rom.ScrapeQuery) ([]rom.CoverOption, error) {
	var failures upstreamErrors
	found := client.identify(ctx, query, &failures)
	var candidates []coverCandidate
	if found.match != nil {
		if cover := client.hasheousCoverURL(found.match); cover != "" {
			candidates = append(candidates, coverCandidate{source: SourceHasheous, url: cover})
		}
	}
	if found.entry != nil {
		candidates = append(candidates, client.libretroCovers(ctx, found.system, found.entry)...)
	}
	if found.match != nil {
		candidates = append(candidates, client.moreSources(ctx, found.match, &failures).covers...)
	}

	contents := make([][]byte, len(candidates))
	slots := make(chan struct{}, coverFetches)
	var fetches sync.WaitGroup
	for index, candidate := range candidates {
		fetches.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				return
			}
			content, err := client.fetchImage(ctx, candidate.url)
			if err == nil {
				contents[index] = content
			} else if !errors.Is(err, errUpstreamNoHit) {
				failures.add(err)
			}
		})
	}
	fetches.Wait()

	var options []rom.CoverOption
	for index, candidate := range candidates {
		if contents[index] != nil {
			options = append(options, rom.CoverOption{Source: candidate.source, Region: candidate.region, Content: contents[index]})
		}
	}
	if len(options) == 0 {
		if errs := failures.all(); len(errs) > 0 {
			return nil, fault.UpstreamUnavailable("metadata services are unavailable, try again later", errors.Join(errs...))
		}
	}
	return options, ctx.Err()
}

// linkSources maps the databases Hasheous links games to onto the names links are kept under,
// in the order a ROM's page lists them.
var linkSources = []struct{ hasheous, name string }{
	{"IGDB", "igdb"},
	{"MobyGames", "mobygames"},
	{"Wikipedia", "wikipedia"},
	{"RetroAchievements", "retroachievements"},
	{"TheGamesDb", "thegamesdb"},
	{"ScreenScraper", "screenscraper"},
	{"LaunchBox", "launchbox"},
	{"GiantBomb", "giantbomb"},
}

// LinkSourceManual names the link to a game's manual.
const LinkSourceManual = "manual"

// gameLinks are the pages about match in other databases, and its manual at Vimm's Lair when
// Hasheous knows of one. Only web addresses are kept.
func gameLinks(match *hasheousMatch) []romdomain.ExternalLink {
	var links []romdomain.ExternalLink
	for _, source := range linkSources {
		for _, link := range match.Metadata {
			if strings.EqualFold(link.Source, source.hasheous) && link.Status == "Mapped" && isWebAddress(link.Link) {
				links = append(links, romdomain.ExternalLink{Source: source.name, URL: link.Link})
				break
			}
		}
	}
	if manual := match.attribute("VIMMManualId"); numericID.MatchString(manual) {
		links = append(links, romdomain.ExternalLink{Source: LinkSourceManual, URL: "https://vimm.net/manual/" + manual})
	}
	return links
}

func isWebAddress(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && len(address) <= 512
}

// languageNames lists the names of the languages in byCode, sorted, without blanks or repeats.
func languageNames(byCode map[string]string) []string {
	names := make([]string, 0, len(byCode))
	for _, name := range byCode {
		if name = strings.TrimSpace(name); name != "" && !strings.Contains(name, ",") && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

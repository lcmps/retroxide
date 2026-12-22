package rom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

const (
	// coverOptionsKept is how many ROMs' cover options are kept at once: those of the few ROMs
	// someone is choosing a cover for.
	coverOptionsKept = 8
	// coverOptionsFor is how long listed options are kept to show and choose from.
	coverOptionsFor = 30 * time.Minute
)

// CoverOptions lists the covers the metadata sources have of a ROM, downloading them all, so the
// list shows only covers that exist and choosing one needs no further download.
func (service *Service) CoverOptions(ctx context.Context, requester identity.Requester, romID string) (CoverOptionsResponseDTO, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return CoverOptionsResponseDTO{}, err
	}
	options, err := service.listCoverOptions(ctx, rom)
	if err != nil {
		return CoverOptionsResponseDTO{}, err
	}
	token := signFor(service.imageSigner(requester), rom.ID)
	current := ""
	if rom.Identity.CoverArtPath != nil {
		current = filepath.Base(*rom.Identity.CoverArtPath)
	}
	items := make([]CoverOptionDTO, 0, len(options))
	for _, option := range options {
		items = append(items, CoverOptionDTO{
			ID: option.id, Source: option.source, Region: option.region,
			URL:     *imageURL(rom.ID, "cover/option/"+option.id, &option.digest, token),
			Current: option.digest == current,
		})
	}
	return CoverOptionsResponseDTO{Item: items}, nil
}

// OpenCoverOption opens one of the covers CoverOptions listed.
func (service *Service) OpenCoverOption(ctx context.Context, requester identity.Requester, romID, optionID string) (Image, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return Image{}, err
	}
	option, err := service.coverOption(ctx, rom, optionID)
	if err != nil {
		return Image{}, err
	}
	return Image{
		StoredContent: StoredContent{ReadSeekCloser: readSeekNopCloser{bytes.NewReader(option.content)}, Size: int64(len(option.content))},
		Version:       option.digest,
	}, nil
}

// ChooseCover makes one of the covers CoverOptions listed the ROM's cover.
func (service *Service) ChooseCover(ctx context.Context, requester identity.Requester, romID, optionID string) (ROMDetailDTO, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	option, err := service.coverOption(ctx, rom, optionID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.storeCover(ctx, &rom.Identity, option.content); err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.repository.UpdateROM(ctx, *rom); err != nil {
		return ROMDetailDTO{}, err
	}
	details := map[string]any{"source": option.source}
	if option.region != "" {
		details["region"] = option.region
	}
	service.record(ctx, requester, auditdomain.ActionROMCoverChosen, rom.ID, rom.Identity.Title, details)
	return service.detail(ctx, requester, *rom)
}

// listCoverOptions downloads the covers the sources have of rom, keeps them for a while, and
// returns them. The same image from two sources is listed once, under the first.
func (service *Service) listCoverOptions(ctx context.Context, rom *romdomain.ROM) ([]keptCoverOption, error) {
	finder, ok := service.scraper.(CoverFinder)
	if !ok || service.scraper == nil {
		return nil, fault.Internal(errors.New("no cover sources are configured"))
	}
	query, err := service.scrapeQuery(ctx, rom)
	if err != nil {
		return nil, err
	}
	found, err := finder.CoverOptions(ctx, query)
	if err != nil {
		return nil, err
	}
	options := make([]keptCoverOption, 0, len(found))
	seen := make(map[string]bool, len(found))
	for _, option := range found {
		sum := sha256.Sum256(option.Content)
		digest := hex.EncodeToString(sum[:])
		if seen[digest] {
			continue
		}
		seen[digest] = true
		options = append(options, keptCoverOption{
			id: digest[:imageVersionLength], digest: digest, source: option.Source, region: option.Region, content: option.Content,
		})
	}
	service.coverOptions.put(rom.ID, options, time.Now())
	return options, nil
}

// coverOption finds a listed cover of rom; options no longer kept are listed again first.
func (service *Service) coverOption(ctx context.Context, rom *romdomain.ROM, optionID string) (keptCoverOption, error) {
	options, ok := service.coverOptions.get(rom.ID, time.Now())
	if !ok {
		var err error
		if options, err = service.listCoverOptions(ctx, rom); err != nil {
			return keptCoverOption{}, err
		}
	}
	for _, option := range options {
		if option.id == optionID {
			return option, nil
		}
	}
	return keptCoverOption{}, fault.NotFound()
}

// keptCoverOption is a downloaded cover option, named by the start of its SHA-256.
type keptCoverOption struct {
	id, digest     string
	source, region string
	content        []byte
}

// coverOptionCache keeps the cover options last listed for a few ROMs. Its zero value is ready.
type coverOptionCache struct {
	mu    sync.Mutex
	byROM map[string]keptCoverOptions
}

type keptCoverOptions struct {
	options  []keptCoverOption
	listedAt time.Time
}

// put keeps romID's options, letting go of the longest kept when there are too many.
func (cache *coverOptionCache) put(romID string, options []keptCoverOption, now time.Time) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.byROM == nil {
		cache.byROM = make(map[string]keptCoverOptions)
	}
	for id, kept := range cache.byROM {
		if now.Sub(kept.listedAt) > coverOptionsFor {
			delete(cache.byROM, id)
		}
	}
	if _, listed := cache.byROM[romID]; !listed && len(cache.byROM) >= coverOptionsKept {
		oldest := ""
		for id, kept := range cache.byROM {
			if oldest == "" || kept.listedAt.Before(cache.byROM[oldest].listedAt) {
				oldest = id
			}
		}
		delete(cache.byROM, oldest)
	}
	cache.byROM[romID] = keptCoverOptions{options: options, listedAt: now}
}

// get returns romID's options while they are kept.
func (cache *coverOptionCache) get(romID string, now time.Time) ([]keptCoverOption, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	kept, ok := cache.byROM[romID]
	if !ok || now.Sub(kept.listedAt) > coverOptionsFor {
		return nil, false
	}
	return kept.options, true
}

// readSeekNopCloser serves bytes in memory as stored content.
type readSeekNopCloser struct{ *bytes.Reader }

func (readSeekNopCloser) Close() error { return nil }

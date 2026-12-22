package dat

import (
	"context"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

const (
	defaultMissingLimit = 50
	maxMissingLimit     = 200
	maxRegionLength     = 64
	maxSearchLength     = 200
	// MaxMissingExport is the most titles an export of the missing list holds.
	MaxMissingExport = 50000
	// exportPage is how many titles an export reads at a time.
	exportPage = 1000
)

// GameFilter picks the games of a DAT that count.
type GameFilter struct {
	// Region keeps games released in it; "" keeps all.
	Region string
	// Exclude leaves out games with any of these flags.
	Exclude []datdomain.Flag
	// Search keeps titles containing it, case ignored.
	Search string
}

// Owner limits the files that count as owned to one uploader's; nil counts every file.
type Owner = *string

// MissingGame is a game of the DAT that the library lacks.
type MissingGame struct {
	Name    string   `json:"name"`
	Regions []string `json:"regions"`
	Flags   []string `json:"flags" ts:"DatFlag"`
	// Disc is the game's disc number, or 0 for a game of one file.
	Disc int `json:"disc,omitempty"`
}

// MissingTitle is a title the library lacks, or lacks some discs of.
type MissingTitle struct {
	Title string `json:"title"`
	// Discs is how many discs the title has, or 0 for a game of one file; MissingDiscs lists
	// the numbers of those missing.
	Discs        int           `json:"discs,omitempty"`
	MissingDiscs []int         `json:"missing_discs,omitempty"`
	Games        []MissingGame `json:"games"`
}

// CollectionRepository counts what the library holds of DATs.
type CollectionRepository interface {
	// Completeness counts the titles of a DAT that pass filter, and those owned, a title of
	// several discs being owned when every disc is.
	Completeness(ctx context.Context, datFileID int64, platform string, owner Owner, filter GameFilter) (owned, total int, err error)
	// MissingTitles lists up to limit titles not wholly owned, by title, after the title given.
	MissingTitles(ctx context.Context, datFileID int64, platform string, owner Owner, filter GameFilter, after string, limit int) ([]MissingTitle, error)
}

// DATSummary names the DAT a result comes from.
type DATSummary struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source" ts:"DatSource"`
	Tracks  string `json:"tracks" ts:"DatTracks"`
}

// PlatformCompleteness is how much of a platform's DAT the library holds.
type PlatformCompleteness struct {
	Platform     string     `json:"platform"`
	PlatformName string     `json:"platform_name"`
	Owned        int        `json:"owned"`
	Total        int        `json:"total"`
	DAT          DATSummary `json:"dat"`
}

// CompletenessQuery filters completeness and missing lists. Flagged games are left out, except
// aftermarket ones, unless Include names their flags.
type CompletenessQuery struct {
	Platform string
	Region   string
	Include  []string
	Search   string
	Limit    int
	Cursor   string
}

// MissingPage is a page of the titles a platform's library lacks.
type MissingPage struct {
	Platform   string         `json:"platform"`
	DAT        DATSummary     `json:"dat"`
	Items      []MissingTitle `json:"items"`
	NextCursor *string        `json:"next_cursor"`
}

// CollectionAPI tells everyone signed in how complete their collection is.
type CollectionAPI interface {
	Completeness(ctx context.Context, requester identity.Requester, query CompletenessQuery) ([]PlatformCompleteness, error)
	Missing(ctx context.Context, requester identity.Requester, query CompletenessQuery) (MissingPage, error)
	// ExportMissing passes each title the missing list holds to write, in order, up to
	// MaxMissingExport; query's cursor and limit are ignored. It returns the DAT the list is of
	// before writing anything, through started, so a refusal comes before any title.
	ExportMissing(ctx context.Context, requester identity.Requester, query CompletenessQuery, started func(platform string, dat DATSummary) error, write func(MissingTitle) error) error
}

// Collection counts each person's ROMs against the DATs: everything for administrators, and
// their own uploads for everyone else.
type Collection struct {
	files      Repository
	repository CollectionRepository
}

var _ CollectionAPI = (*Collection)(nil)

func NewCollection(files Repository, repository CollectionRepository) *Collection {
	return &Collection{files: files, repository: repository}
}

func summary(file File) DATSummary {
	return DATSummary{Name: file.Name, Version: file.Version, Source: string(file.Source), Tracks: string(file.Tracks)}
}

func ownerOf(requester identity.Requester) (Owner, error) {
	switch {
	case requester.IsAdmin():
		return nil, nil
	case requester.Role == identity.RoleUser && requester.UserID != "":
		return &requester.UserID, nil
	}
	return nil, fault.Forbidden()
}

// filterOf reads a query's filter, refusing unknown flags.
func filterOf(query CompletenessQuery) (GameFilter, error) {
	filter := GameFilter{Region: strings.TrimSpace(query.Region), Search: strings.TrimSpace(query.Search)}
	if len(filter.Region) > maxRegionLength || len(filter.Search) > maxSearchLength {
		return GameFilter{}, fault.Validation("region or search is too long")
	}
	included := map[datdomain.Flag]bool{datdomain.FlagAftermarket: true}
	for _, raw := range query.Include {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		flag, ok := datdomain.ParseFlag(raw)
		if !ok {
			return GameFilter{}, fault.Validation("unknown flag " + raw)
		}
		included[flag] = true
	}
	for _, flag := range datdomain.Flags() {
		if !included[flag] {
			filter.Exclude = append(filter.Exclude, flag)
		}
	}
	return filter, nil
}

func (collection *Collection) Completeness(ctx context.Context, requester identity.Requester, query CompletenessQuery) ([]PlatformCompleteness, error) {
	owner, err := ownerOf(requester)
	if err != nil {
		return nil, err
	}
	filter, err := filterOf(query)
	if err != nil {
		return nil, err
	}
	filter.Search = ""
	files, err := collection.files.ListDATFiles(ctx)
	if err != nil {
		return nil, err
	}
	results := []PlatformCompleteness{}
	for _, file := range files {
		if file.State != datdomain.StateActive {
			continue
		}
		owned, total, err := collection.repository.Completeness(ctx, file.ID, file.Platform, owner, filter)
		if err != nil {
			return nil, err
		}
		results = append(results, PlatformCompleteness{
			Platform: file.Platform, PlatformName: romdomain.PlatformName(file.Platform),
			Owned: owned, Total: total, DAT: summary(file),
		})
	}
	return results, nil
}

// missingList is what listing a platform's missing titles needs, checked once.
type missingList struct {
	owner    Owner
	filter   GameFilter
	platform string
	active   File
}

// missingOf checks a request for a platform's missing titles: the requester, the filters, and the
// platform's active DAT, which is not found when it has none.
func (collection *Collection) missingOf(ctx context.Context, requester identity.Requester, query CompletenessQuery) (missingList, error) {
	owner, err := ownerOf(requester)
	if err != nil {
		return missingList{}, err
	}
	filter, err := filterOf(query)
	if err != nil {
		return missingList{}, err
	}
	platform := strings.ToLower(strings.TrimSpace(query.Platform))
	if platform == "" {
		return missingList{}, fault.Validation("platform is required")
	}
	active, err := collection.files.ActiveDAT(ctx, platform)
	if err != nil {
		return missingList{}, err
	}
	if active == nil {
		return missingList{}, fault.NotFound()
	}
	return missingList{owner: owner, filter: filter, platform: platform, active: *active}, nil
}

func (collection *Collection) Missing(ctx context.Context, requester identity.Requester, query CompletenessQuery) (MissingPage, error) {
	limit := query.Limit
	switch {
	case limit == 0:
		limit = defaultMissingLimit
	case limit < 0 || limit > maxMissingLimit:
		return MissingPage{}, fault.Validation("limit must be from 1 to 200")
	}
	list, err := collection.missingOf(ctx, requester, query)
	if err != nil {
		return MissingPage{}, err
	}
	platform, active := list.platform, &list.active
	titles, err := collection.repository.MissingTitles(ctx, active.ID, platform, list.owner, list.filter, query.Cursor, limit+1)
	if err != nil {
		return MissingPage{}, err
	}
	page := MissingPage{Platform: platform, DAT: summary(*active), Items: titles}
	if len(titles) > limit {
		page.Items = titles[:limit]
		next := page.Items[limit-1].Title
		page.NextCursor = &next
	}
	if page.Items == nil {
		page.Items = []MissingTitle{}
	}
	return page, nil
}

func (collection *Collection) ExportMissing(ctx context.Context, requester identity.Requester, query CompletenessQuery, started func(platform string, dat DATSummary) error, write func(MissingTitle) error) error {
	list, err := collection.missingOf(ctx, requester, query)
	if err != nil {
		return err
	}
	if err := started(list.platform, summary(list.active)); err != nil {
		return err
	}
	cursor, written := "", 0
	for written < MaxMissingExport {
		size := min(exportPage, MaxMissingExport-written)
		titles, err := collection.repository.MissingTitles(ctx, list.active.ID, list.platform, list.owner, list.filter, cursor, size)
		if err != nil {
			return err
		}
		for _, title := range titles {
			if err := write(title); err != nil {
				return err
			}
		}
		written += len(titles)
		if len(titles) < size {
			return nil
		}
		cursor = titles[len(titles)-1].Title
	}
	return nil
}

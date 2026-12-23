package persistence

import (
	"context"
	"strings"

	"gorm.io/gorm"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/rom"
	datdomain "github.com/lcmps/retroxide/domain/dat"
)

var _ appdat.CollectionRepository = (*Repositories)(nil)

// ownedGames selects the DAT game names that platform's good files match, counting only
// owner's files when owner is set. A file matching a known bad dump does not count.
func ownedGames(db *gorm.DB, platform string, owner appdat.Owner) *gorm.DB {
	// CROSS JOIN keeps SQLite walking from the platform's ROMs to their files; left to choose,
	// it can start from every verified file and scan the platform's ROMs for each. MySQL reads
	// CROSS JOIN ... ON as an inner join.
	query := db.Table("rom AS r").Distinct("f.dat_game").
		Joins("CROSS JOIN rom_disc AS d ON d.rom_id = r.id").
		Joins("CROSS JOIN rom_file AS f ON f.id = d.rom_file_id").
		Where("r.platform_key = ? AND f.dat_status = ? AND f.dat_game IS NOT NULL", strings.ToLower(platform), string(datdomain.StatusVerified)).
		Where("(f.dat_flags IS NULL OR f.dat_flags NOT LIKE ?)", "%"+string(datdomain.FlagBad)+"%")
	if owner != nil {
		query = query.Where("r.uploader_id = ?", *owner)
	}
	return query
}

// filterGames keeps a DAT's games that filter passes. Flag names never contain one another, so
// a LIKE finds a flag in the comma-separated list.
func filterGames(query *gorm.DB, filter appdat.GameFilter, search bool) *gorm.DB {
	if filter.Region != "" {
		query = query.Where("g.regions LIKE ? ESCAPE '!'", "%,"+escapeLike(filter.Region)+",%")
	}
	for _, flag := range filter.Exclude {
		query = query.Where("g.flags NOT LIKE ?", "%"+string(flag)+"%")
	}
	if search && filter.Search != "" {
		query = query.Where("LOWER(g.title_key) LIKE ? ESCAPE '!'", "%"+escapeLike(strings.ToLower(filter.Search))+"%")
	}
	return query
}

// Completeness counts a DAT's titles, and the titles not wholly owned: a title is missing
// when any of its games is. The owned names are an IN subquery, which both databases read once
// into a lookup, whatever they guess of the games' filters.
func (repositories *Repositories) Completeness(ctx context.Context, datFileID int64, platform string, owner appdat.Owner, filter appdat.GameFilter) (int, int, error) {
	db := repositories.DB.WithContext(ctx)
	var counts struct {
		Total   int64 `gorm:"column:total"`
		Missing int64 `gorm:"column:missing"`
	}
	if err := filterGames(db.Table("dat_game AS g").
		Select("COUNT(DISTINCT g.title_key) AS total, COUNT(DISTINCT CASE WHEN g.name NOT IN (?) THEN g.title_key END) AS missing", ownedGames(db, platform, owner)).
		Where("g.dat_file_id = ?", datFileID), filter, true).
		Scan(&counts).Error; err != nil {
		return 0, 0, databaseError("counting owned games", err)
	}
	return int(counts.Total - counts.Missing), int(counts.Total), nil
}

type missingGameRow struct {
	TitleKey string `gorm:"column:title_key"`
	Name     string `gorm:"column:name"`
	Regions  string `gorm:"column:regions"`
	Flags    string `gorm:"column:flags"`
	Disc     *int   `gorm:"column:disc"`
	Owned    int    `gorm:"column:owned"`
}

func (repositories *Repositories) MissingTitles(ctx context.Context, datFileID int64, platform string, owner appdat.Owner, filter appdat.GameFilter, after string, limit int) ([]appdat.MissingTitle, error) {
	db := repositories.DB.WithContext(ctx)
	keysQuery := filterGames(db.Table("dat_game AS g").Distinct("g.title_key").
		Where("g.dat_file_id = ? AND g.name NOT IN (?)", datFileID, ownedGames(db, platform, owner)), filter, true)
	if after != "" {
		keysQuery = keysQuery.Where("g.title_key > ?", after)
	}
	var keys []string
	if err := keysQuery.Order("g.title_key").Limit(limit).Pluck("g.title_key", &keys).Error; err != nil {
		return nil, databaseError("listing missing games", err)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var rows []missingGameRow
	if err := filterGames(db.Table("dat_game AS g").
		Select("g.title_key, g.name, g.regions, g.flags, g.disc, CASE WHEN g.name IN (?) THEN 1 ELSE 0 END AS owned", ownedGames(db, platform, owner)).
		Where("g.dat_file_id = ? AND g.title_key IN ?", datFileID, keys), filter, false).
		Order("g.title_key, g.disc, g.name").Scan(&rows).Error; err != nil {
		return nil, databaseError("listing missing games", err)
	}
	titles := make([]appdat.MissingTitle, 0, len(keys))
	index := map[string]int{}
	for _, key := range keys {
		index[key] = len(titles)
		titles = append(titles, appdat.MissingTitle{Title: key, Games: []appdat.MissingGame{}})
	}
	for _, row := range rows {
		title := &titles[index[row.TitleKey]]
		disc := 0
		if row.Disc != nil {
			disc = *row.Disc
			title.Discs++
		}
		if row.Owned == 1 {
			continue
		}
		if disc > 0 {
			title.MissingDiscs = append(title.MissingDiscs, disc)
		}
		flags := []string{}
		for _, flag := range datdomain.SplitFlags(row.Flags) {
			flags = append(flags, string(flag))
		}
		title.Games = append(title.Games, appdat.MissingGame{Name: row.Name, Regions: splitRegions(row.Regions), Flags: flags, Disc: disc})
	}
	return titles, nil
}

func splitRegions(stored string) []string {
	stored = strings.Trim(stored, ",")
	if stored == "" {
		return []string{}
	}
	return strings.Split(stored, ",")
}

type fileVerificationRow struct {
	ID         string  `gorm:"column:id"`
	Status     *string `gorm:"column:dat_status"`
	Game       *string `gorm:"column:dat_game"`
	Flags      *string `gorm:"column:dat_flags"`
	VerifiedAt *string `gorm:"column:verified_at"`
	DATName    *string `gorm:"column:dat_name"`
	DATVersion *string `gorm:"column:dat_version"`
	DATSource  *string `gorm:"column:dat_source"`
	DATTracks  *string `gorm:"column:dat_tracks"`
	DiscXISO   *bool   `gorm:"column:disc_xiso"`
}

// FileVerifications returns the last check of each of the files given that was checked.
func (repositories *Repositories) FileVerifications(ctx context.Context, romFileIDs []string) (map[string]rom.FileVerification, error) {
	results := map[string]rom.FileVerification{}
	if len(romFileIDs) == 0 {
		return results, nil
	}
	var rows []fileVerificationRow
	if err := repositories.DB.WithContext(ctx).Table("rom_file AS f").
		Select("f.id, f.dat_status, f.dat_game, f.dat_flags, f.verified_at, f.disc_xiso, df.name AS dat_name, df.version AS dat_version, df.source AS dat_source, df.tracks AS dat_tracks").
		Joins("LEFT JOIN dat_file AS df ON df.id = f.dat_file_id").
		Where("f.id IN ? AND f.dat_status IS NOT NULL", romFileIDs).Scan(&rows).Error; err != nil {
		return nil, databaseError("reading verifications", err)
	}
	for _, row := range rows {
		result := rom.FileVerification{Status: *row.Status, Flags: []string{}, XISO: row.DiscXISO != nil && *row.DiscXISO}
		if row.Game != nil {
			result.Game = *row.Game
		}
		if row.Flags != nil {
			for _, flag := range datdomain.SplitFlags(*row.Flags) {
				result.Flags = append(result.Flags, string(flag))
			}
		}
		if row.VerifiedAt != nil {
			at := parseSQLTime(*row.VerifiedAt)
			result.VerifiedAt = &at
		}
		if row.DATName != nil {
			result.DAT = &rom.VerificationDATDTO{Name: *row.DATName, Version: deref(row.DATVersion), Source: deref(row.DATSource), Tracks: deref(row.DATTracks)}
		}
		results[row.ID] = result
	}
	return results, nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/rom"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UpsertROMFile inserts romFile, reporting an already-exists conflict when identical content is stored.
func (repositories *Repositories) UpsertROMFile(ctx context.Context, romFile romdomain.ROMFile) (romdomain.ROMFile, error) {
	model := romFileModel(romFile)
	if err := repositories.DB.WithContext(ctx).Create(&model).Error; err != nil {
		existing, lookupErr := repositories.FindROMFileBySHA256(ctx, model.SHA256)
		if lookupErr == nil && existing != nil {
			return romdomain.ROMFile{}, classifyROMFileConflict(existing.ID, existing.Hash, romFile.Hash)
		}
		// File IDs are made from their content's hash, and a file keeps its ID when a disc is
		// compressed or a CHD takes its place. A taken ID is so this very content, kept since in
		// another form: the disc is already in the library.
		if lookupErr == nil && isUniqueViolation(err) {
			if held, findErr := repositories.FindROMFileByID(ctx, model.ID); findErr == nil && held != nil {
				return romdomain.ROMFile{}, fault.ROMAlreadyExists(held.ID, romFile.Hash.SHA256)
			}
		}
		return romdomain.ROMFile{}, databaseError("upserting rom file", err)
	}
	// The row is exactly the model just written; reading it back would be a wasted round trip.
	return romFileEntity(model)
}

func classifyROMFileConflict(existingID string, existingHash, incomingHash romdomain.ROMHash) error {
	if !existingHash.MatchesContent(incomingHash) {
		return fault.Internal(errors.New("sha256 collision with differing rom hash bundle"))
	}
	return fault.ROMAlreadyExists(existingID, incomingHash.SHA256)
}

// SaveROM creates or updates a ROM's metadata. An update never writes rom_file_id, uploader_id
// or disc_group, so a stale copy cannot undo a disc attached meanwhile. A ROM with no discs gets
// disc 1 for its file.
func (repositories *Repositories) SaveROM(ctx context.Context, rom romdomain.ROM) error {
	model := romModel(rom)
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Find then create or update, rather than an upsert: on MySQL ON DUPLICATE KEY UPDATE
		// also fires on the (uploader_id, disc_group) key and would overwrite another ROM.
		var existing int64
		if err := tx.Model(&ROMModel{}).Where("id = ?", model.ID).Count(&existing).Error; err != nil {
			return err
		}
		if existing == 0 {
			if model.AddedAt == nil {
				added := sqlTimestamp(time.Now())
				model.AddedAt = &added
			}
			if err := tx.Create(&model).Error; err != nil {
				return err
			}
		} else if err := tx.Model(&ROMModel{}).Where("id = ?", model.ID).Select(romMetadataColumns).Updates(&model).Error; err != nil {
			return err
		}
		var discs int64
		if err := tx.Model(&ROMDiscModel{}).Where("rom_id = ?", model.ID).Count(&discs).Error; err != nil || discs > 0 {
			return err
		}
		return tx.Create(&ROMDiscModel{ROMID: model.ID, ROMFileID: model.ROMFileID, Number: 1}).Error
	})
	if err != nil {
		return databaseError("saving rom", err)
	}
	return nil
}

// UpdateROM writes an existing ROM's metadata. It never writes id, uploader_id, rom_file_id or
// disc_group, and never creates a row or a disc: a ROM merged away or deleted since the caller
// loaded it is not found, so a slow scrape cannot bring it back.
func (repositories *Repositories) UpdateROM(ctx context.Context, rom romdomain.ROM) error {
	model := romModel(rom)
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Locked, and checked by lookup: MySQL reports no affected rows for an unchanged row.
		var existing ROMModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", model.ID).Take(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound()
			}
			return err
		}
		return tx.Model(&ROMModel{}).Where("id = ?", model.ID).Select(romMetadataColumns).Updates(&model).Error
	})
	if err != nil {
		if _, ok := errors.AsType[*fault.Error](err); ok {
			return err
		}
		return databaseError("updating rom", err)
	}
	return nil
}

// romMetadataColumns are the columns an update of an existing ROM writes.
var romMetadataColumns = []string{
	"title", "platform", "region", "version", "identified_by", "confidence",
	"cover_art_path", "cover_thumb_path", "publisher", "release_year", "genre",
	"description", "title_screen_path", "screenshot_path", "languages", "links",
}

// ListROMsWithFiles returns up to limit+1 ROMs in filter.Sort order, so callers can detect a
// next page.
func (repositories *Repositories) ListROMsWithFiles(ctx context.Context, limit int, filter rom.ROMFilter) ([]romdomain.ROMWithFile, error) {
	base := func() *gorm.DB { return repositories.filteredROMs(ctx, filter) }
	column, sorted := sortColumns[filter.Sort.Field]
	if !sorted {
		query := base()
		if filter.After != nil {
			query = query.Where("r.id > ?", filter.After.ID)
		}
		return scanROMsWithFiles(query.Order("r.id ASC").Limit(limit+1), "listing roms")
	}
	return listSortedROMs(base, column, filter, limit+1)
}

// CountROMs counts the ROMs a listing with filter returns over all its pages; the sort and the
// cursor do not change the count and are ignored.
func (repositories *Repositories) CountROMs(ctx context.Context, filter rom.ROMFilter) (uint64, error) {
	var count int64
	if err := repositories.filteredROMs(ctx, filter).Count(&count).Error; err != nil {
		return 0, databaseError("counting roms", err)
	}
	return uint64(count), nil
}

// filteredROMs selects the ROMs, joined to their files, that filter's uploader, platform and
// search match.
// ListROMIDs returns up to limit IDs of ROMs matching filter, by title and then ID.
func (repositories *Repositories) ListROMIDs(ctx context.Context, filter rom.ROMFilter, limit int) ([]string, error) {
	var ids []string
	if err := repositories.filteredROMs(ctx, filter).Order("r.title ASC, r.id ASC").Limit(limit).Pluck("r.id", &ids).Error; err != nil {
		return nil, databaseError("listing selected roms", err)
	}
	return ids, nil
}

func (repositories *Repositories) filteredROMs(ctx context.Context, filter rom.ROMFilter) *gorm.DB {
	query := repositories.DB.WithContext(ctx).
		Table("rom AS r").
		Joins("JOIN rom_file AS f ON f.id = r.rom_file_id")
	if filter.UploaderID != nil {
		query = query.Where("r.uploader_id = ?", *filter.UploaderID)
	}
	if filter.Platform != nil && *filter.Platform != "" {
		// platform_key is the generated, indexed LOWER(platform) column.
		query = query.Where("r.platform_key = ?", strings.ToLower(*filter.Platform))
	}
	if filter.Search != nil && strings.TrimSpace(*filter.Search) != "" {
		query = searchROMs(query, strings.TrimSpace(*filter.Search))
	}
	if filter.Verification != nil {
		// Any disc of the ROM: a title with one mismatched disc is found among mismatches.
		discs := "EXISTS (SELECT 1 FROM rom_disc AS vd JOIN rom_file AS vf ON vf.id = vd.rom_file_id WHERE vd.rom_id = r.id AND "
		switch *filter.Verification {
		case "pending":
			query = query.Where(discs + "vf.dat_status IS NULL)")
		case "flagged":
			query = query.Where(discs + "vf.dat_flags IS NOT NULL AND vf.dat_flags <> '')")
		default:
			query = query.Where(discs+"vf.dat_status = ?)", *filter.Verification)
		}
	}
	if filter.Library != nil && *filter.Library != "" {
		in := "EXISTS (SELECT 1 FROM library_item AS li JOIN library AS l ON l.id = li.library_id WHERE li.rom_id = r.id AND li.library_id = ?"
		if filter.UploaderID != nil {
			query = query.Where(in+" AND l.user_id = ?)", *filter.Library, *filter.UploaderID)
		} else {
			query = query.Where(in+")", *filter.Library)
		}
	}
	return query
}

// sortColumns maps sort fields to their columns. The listing compares them case-insensitively:
// MySQL through the column collation, SQLite with NOCASE, matching migration 20's indexes.
var sortColumns = map[rom.SortField]string{
	rom.SortTitle:     "r.title",
	rom.SortRelease:   "r.release_year",
	rom.SortPublisher: "r.publisher",
	rom.SortGenre:     "r.genre",
}

// listSortedROMs reads up to count ROMs ordered by column, then ID, in the sort's direction,
// with ROMs lacking a value last. It reads ROMs that have a value first and, if the page is not
// full, continues with those that do not (ordered by ID), so each part walks an index in order
// instead of sorting the whole match.
func listSortedROMs(base func() *gorm.DB, column string, filter rom.ROMFilter, count int) ([]romdomain.ROMWithFile, error) {
	direction, compare := "ASC", ">"
	if filter.Sort.Descending {
		direction, compare = "DESC", "<"
	}
	var rows []romdomain.ROMWithFile
	if filter.After == nil || filter.After.Value != nil {
		ordered := column
		if !isMySQL(base()) {
			ordered += " COLLATE NOCASE"
		}
		query := base().Where(column + " IS NOT NULL")
		if after := filter.After; after != nil {
			query = query.Where(
				fmt.Sprintf("(%[1]s %[2]s ? OR (%[1]s = ? AND r.id %[2]s ?))", ordered, compare),
				*after.Value, *after.Value, after.ID,
			)
		}
		valued, err := scanROMsWithFiles(query.Order(ordered+" "+direction+", r.id "+direction).Limit(count), "listing sorted roms")
		if err != nil || len(valued) >= count {
			return valued, err
		}
		rows = valued
	}
	query := base().Where(column + " IS NULL")
	if filter.After != nil && filter.After.Value == nil {
		query = query.Where("r.id > ?", filter.After.ID)
	}
	missing, err := scanROMsWithFiles(query.Order("r.id ASC").Limit(count-len(rows)), "listing sorted roms")
	if err != nil {
		return nil, err
	}
	return append(rows, missing...), nil
}

const (
	// sqliteTrigramLength is the shortest term the trigram index can match.
	sqliteTrigramLength = 3
	// mysqlMinTokenLength is InnoDB's default innodb_ft_min_token_size, the shortest indexed word.
	mysqlMinTokenLength = 3
)

// searchROMs matches term case-insensitively against the title or platform, using a full-text
// index so a search does not read every ROM; terms too short for the index fall back to a scan.
// SQLite's trigram index matches any substring. MySQL's word index matches words by prefix, then
// a LIKE confirms the whole term appears as typed, so "mario k" finds "Super Mario Kart" but a
// fragment from inside a word ("ario") does not. Both dialects' LIKE is already case-insensitive
// (ASCII in SQLite, the column collation in MySQL), so no LOWER() is needed.
func searchROMs(query *gorm.DB, term string) *gorm.DB {
	pattern := "%" + escapeLike(term) + "%"
	substring := "(r.title LIKE ? ESCAPE '!' OR r.platform LIKE ? ESCAPE '!')"
	if isMySQL(query) {
		if words := mysqlFullTextWords(term); words != "" {
			return query.Where("MATCH(r.title, r.platform) AGAINST (? IN BOOLEAN MODE) AND "+substring, words, pattern, pattern)
		}
		return query.Where(substring, pattern, pattern)
	}
	if utf8.RuneCountInString(term) < sqliteTrigramLength {
		return query.Where(substring, pattern, pattern)
	}
	// A quoted FTS5 phrase is matched as a substring by the trigram tokenizer.
	phrase := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	return query.Where("r.id IN (SELECT k.rom_id FROM rom_search AS s JOIN rom_search_key AS k ON k.id = s.rowid WHERE rom_search MATCH ?)", phrase)
}

// mysqlFullTextWords builds a boolean-mode query requiring every word of term long enough to be
// indexed, as a prefix ("+mario* +kart*"), or "" when no word is. Words are split the way InnoDB
// tokenizes, on anything but letters and digits, which also drops boolean operators and quotes.
func mysqlFullTextWords(term string) string {
	var required []string
	for _, word := range strings.FieldsFunc(term, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(word) >= mysqlMinTokenLength {
			required = append(required, "+"+word+"*")
		}
	}
	return strings.Join(required, " ")
}

// likeEscaper escapes LIKE wildcards with '!', which behaves the same in SQLite and MySQL
// (unlike backslash, which MySQL also treats as a string-literal escape).
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func escapeLike(value string) string {
	return likeEscaper.Replace(value)
}

// scanROMsWithFiles selects ROM summary columns from a query joining rom AS r and rom_file AS f.
func scanROMsWithFiles(query *gorm.DB, operation string) ([]romdomain.ROMWithFile, error) {
	var rows []struct {
		ROMModel
		SHA256    string  `gorm:"column:sha256"`
		DiscCount int     `gorm:"column:disc_count"`
		DATStatus *string `gorm:"column:dat_status"`
	}
	err := query.
		Select("r.id, r.rom_file_id, r.uploader_id, r.title, r.platform, r.region, r.version, r.identified_by, r.confidence, r.cover_art_path, r.cover_thumb_path, r.publisher, r.release_year, r.genre, r.disc_group, f.sha256, f.dat_status, (SELECT COUNT(*) FROM rom_disc d WHERE d.rom_id = r.id) AS disc_count").
		Scan(&rows).Error
	if err != nil {
		return nil, databaseError(operation, err)
	}
	result := make([]romdomain.ROMWithFile, 0, len(rows))
	for _, row := range rows {
		result = append(result, romdomain.ROMWithFile{ROM: romEntity(row.ROMModel), SHA256: row.SHA256, DiscCount: row.DiscCount, DATStatus: deref(row.DATStatus)})
	}
	return result, nil
}

func (repositories *Repositories) FindROMByID(ctx context.Context, romID string) (*romdomain.ROM, error) {
	model, err := takeOne[ROMModel](repositories.DB.WithContext(ctx).Where("id = ?", romID), "finding rom")
	return mapOptional(model, err, infallible(romEntity))
}

func (repositories *Repositories) FindROMFileByID(ctx context.Context, romFileID string) (*romdomain.ROMFile, error) {
	model, err := takeOne[ROMFileModel](repositories.DB.WithContext(ctx).Where("id = ?", romFileID), "finding rom file")
	return mapOptional(model, err, romFileEntity)
}

func (repositories *Repositories) FindROMFileBySHA256(ctx context.Context, sha256 string) (*romdomain.ROMFile, error) {
	model, err := takeOne[ROMFileModel](repositories.DB.WithContext(ctx).Where("sha256 = ?", sha256), "finding rom file by sha256")
	return mapOptional(model, err, romFileEntity)
}

func (repositories *Repositories) CountROMsByROMFileID(ctx context.Context, romFileID string) (uint64, error) {
	var count int64
	if err := repositories.DB.WithContext(ctx).Model(&ROMDiscModel{}).Where("rom_file_id = ?", romFileID).Count(&count).Error; err != nil {
		return 0, databaseError("counting rom references", err)
	}
	return uint64(count), nil
}

func romModel(rom romdomain.ROM) ROMModel {
	return ROMModel{
		ID: rom.ID, ROMFileID: rom.ROMFileID, UploaderID: rom.UploaderID, DiscGroup: rom.DiscGroup,
		Title: rom.Identity.Title, Platform: rom.Identity.Platform, Region: rom.Identity.Region,
		Version: rom.Identity.Version, IdentifiedBy: rom.Identity.IdentifiedBy,
		Confidence: rom.Identity.Confidence, CoverArtPath: rom.Identity.CoverArtPath, CoverThumbPath: rom.Identity.CoverThumbPath,
		Publisher: rom.Identity.Publisher, ReleaseYear: rom.Identity.ReleaseYear, Genre: rom.Identity.Genre, Description: rom.Identity.Description,
		TitleScreenPath: rom.Identity.TitleScreenPath, ScreenshotPath: rom.Identity.ScreenshotPath,
		Languages: joinedOrNil(rom.Identity.Languages), Links: linksJSON(rom.Identity.Links), AddedAt: timestampOrNil(rom.AddedAt),
	}
}

// joinedOrNil stores a list as comma-separated text, or nil when it is empty.
func joinedOrNil(values []string) *string {
	if len(values) == 0 {
		return nil
	}
	joined := strings.Join(values, ",")
	return &joined
}

// splitOrNil reads what joinedOrNil stored.
func splitOrNil(value *string) []string {
	if value == nil || *value == "" {
		return nil
	}
	return strings.Split(*value, ",")
}

// linksJSON stores links as a JSON array, or nil when there are none.
func linksJSON(links []romdomain.ExternalLink) *string {
	if len(links) == 0 {
		return nil
	}
	encoded, err := json.Marshal(links)
	if err != nil {
		return nil
	}
	text := string(encoded)
	return &text
}

// linksOf reads what linksJSON stored; unreadable text gives no links.
func linksOf(value *string) []romdomain.ExternalLink {
	if value == nil {
		return nil
	}
	var links []romdomain.ExternalLink
	if json.Unmarshal([]byte(*value), &links) != nil {
		return nil
	}
	return links
}

func timestampOrNil(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := sqlTimestamp(*at)
	return &text
}

// timeOrNil reads a stored timestamp; one that cannot be read is left out.
func timeOrNil(value *string) *time.Time {
	if value == nil {
		return nil
	}
	at, err := parseSQLTimestamp(*value)
	if err != nil {
		return nil
	}
	return &at
}

func romEntity(model ROMModel) romdomain.ROM {
	return romdomain.ROM{
		ID: model.ID, ROMFileID: model.ROMFileID, UploaderID: model.UploaderID, DiscGroup: model.DiscGroup,
		Identity: romdomain.ROMIdentity{
			Title: model.Title, Platform: model.Platform, Region: model.Region, Version: model.Version,
			CoverArtPath: model.CoverArtPath, CoverThumbPath: model.CoverThumbPath, IdentifiedBy: model.IdentifiedBy, Confidence: model.Confidence,
			Publisher: model.Publisher, ReleaseYear: model.ReleaseYear, Genre: model.Genre, Description: model.Description,
			TitleScreenPath: model.TitleScreenPath, ScreenshotPath: model.ScreenshotPath,
			Languages: splitOrNil(model.Languages), Links: linksOf(model.Links),
		},
		AddedAt: timeOrNil(model.AddedAt),
	}
}

func romFileModel(romFile romdomain.ROMFile) ROMFileModel {
	return ROMFileModel{
		ID: romFile.ID, SHA256: romFile.Hash.SHA256, SHA1: romFile.Hash.SHA1,
		MD5: romFile.Hash.MD5, CRC32: romFile.Hash.CRC32, Size: romFile.Size,
		StoragePath: romFile.StoragePath, Format: string(fileFormat(romFile.Format)), DiscIdentity: romFile.DiscIdentity,
		SheetPath: romFile.SheetPath, CompressRequested: romFile.CompressRequested,
	}
}

// fileFormat defaults an unset format: files are single files unless found to be discs.
func fileFormat(format romdomain.FileFormat) romdomain.FileFormat {
	if format == "" {
		return romdomain.FormatFile
	}
	return format
}

func romFileEntity(model ROMFileModel) (romdomain.ROMFile, error) {
	hash, err := romdomain.NewROMHash(model.SHA256, model.SHA1, model.MD5, model.CRC32)
	if err != nil {
		return romdomain.ROMFile{}, fault.Internal(fmt.Errorf("invalid persisted rom hash: %w", err))
	}
	file := romdomain.ROMFile{
		ID: model.ID, Hash: hash, Size: model.Size, StoragePath: model.StoragePath,
		Format: fileFormat(romdomain.FileFormat(model.Format)), DiscIdentity: model.DiscIdentity,
		SheetPath: model.SheetPath, CompressRequested: model.CompressRequested,
		CompressFailedReason: model.CompressFailedReason, DiscSerial: textOrEmpty(model.DiscSerial),
		CHDCheck: romdomain.CHDCheck(textOrEmpty(model.CHDCheck)),
	}
	if model.CompressFailedAt != nil {
		at, err := parseSQLTimestamp(*model.CompressFailedAt)
		if err != nil {
			return romdomain.ROMFile{}, fault.Internal(fmt.Errorf("invalid persisted compression failure time: %w", err))
		}
		file.CompressFailedAt = &at
	}
	return file, nil
}

// ListPlatforms groups by the indexed, case-folded platform_key so values differing only in case
// count as one platform, and adds the platforms of BIOS files.
func (repositories *Repositories) ListPlatforms(ctx context.Context, uploaderID *string) ([]rom.PlatformCount, error) {
	var rows []struct {
		Platform string
		Count    uint64
	}
	query := repositories.DB.WithContext(ctx).Model(&ROMModel{}).
		Select("MIN(platform) AS platform, COUNT(*) AS count").Group("platform_key")
	if uploaderID != nil {
		query = query.Where("uploader_id = ?", *uploaderID)
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, databaseError("listing platforms", err)
	}
	counts := make([]rom.PlatformCount, 0, len(rows))
	byKey := make(map[string]int, len(rows))
	for _, row := range rows {
		byKey[strings.ToLower(row.Platform)] = len(counts)
		counts = append(counts, rom.PlatformCount{Platform: row.Platform, Count: row.Count})
	}
	// BIOS files are shared, so every requester sees every platform that has one, with or
	// without games of their own.
	var bios []struct {
		Platform string
		Count    uint64
	}
	if err := repositories.DB.WithContext(ctx).Model(&BIOSModel{}).Select("platform, COUNT(*) AS count").Group("platform").Scan(&bios).Error; err != nil {
		return nil, databaseError("listing bios platforms", err)
	}
	for _, row := range bios {
		if index, ok := byKey[strings.ToLower(row.Platform)]; ok {
			counts[index].BIOSCount = row.Count
			continue
		}
		counts = append(counts, rom.PlatformCount{Platform: row.Platform, BIOSCount: row.Count})
	}
	return counts, nil
}

// ListROMsNeedingThumbnails returns up to limit ROMs with a cover but no thumbnail, by ID.
func (repositories *Repositories) ListROMsNeedingThumbnails(ctx context.Context, limit int) ([]romdomain.ROM, error) {
	var models []ROMModel
	if err := repositories.DB.WithContext(ctx).Where("cover_art_path IS NOT NULL AND cover_thumb_path IS NULL").
		Order("id ASC").Limit(limit).Find(&models).Error; err != nil {
		return nil, databaseError("listing roms needing thumbnails", err)
	}
	roms := make([]romdomain.ROM, 0, len(models))
	for _, model := range models {
		roms = append(roms, romEntity(model))
	}
	return roms, nil
}

// SetCoverThumbnail records a ROM's cover thumbnail, unless its cover changed since the
// thumbnail was made from it.
func (repositories *Repositories) SetCoverThumbnail(ctx context.Context, romID, coverPath, thumbnailPath string) error {
	err := repositories.DB.WithContext(ctx).Model(&ROMModel{}).
		Where("id = ? AND cover_art_path = ?", romID, coverPath).
		Update("cover_thumb_path", thumbnailPath).Error
	if err != nil {
		return databaseError("recording cover thumbnail", err)
	}
	return nil
}

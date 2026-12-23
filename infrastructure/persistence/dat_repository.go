package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	appdat "github.com/lcmps/retroxide/application/dat"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

var _ appdat.Repository = (*Repositories)(nil)

// datInsertBatch is how many rows one INSERT carries. The SQLite driver takes time quadratic in
// a statement's bound values, so small statements are much faster: importing 200,000 entries
// took 19 s at 1,000 rows a statement and 8 s at 100.
const datInsertBatch = 100

// datActivateHook, set by tests, runs between retiring the old DAT and activating the new one.
var datActivateHook func() error

func datFileModel(file appdat.File) DATFileModel {
	model := DATFileModel{
		ID: file.ID, Platform: file.Platform, Source: string(file.Source), Kind: string(file.Kind), Name: file.Name,
		Version: file.Version, SHA256: file.SHA256, State: string(file.State), Games: file.Games, Entries: file.Entries,
		Tracks: string(file.Tracks), Reader: file.Reader, UpdatedAt: file.UpdatedAt.UTC().Format(sqlTimestampLayout),
	}
	if file.Error != "" {
		model.Error = &file.Error
	}
	if file.CreatedBy != "" {
		model.CreatedBy = &file.CreatedBy
	}
	if file.ImportedAt != nil {
		at := file.ImportedAt.UTC().Format(sqlTimestampLayout)
		model.ImportedAt = &at
	}
	return model
}

func datFileEntity(model DATFileModel) appdat.File {
	file := appdat.File{
		ID: model.ID, Platform: model.Platform, Source: datdomain.Source(model.Source), Kind: datdomain.Kind(model.Kind),
		Name: model.Name, Version: model.Version, SHA256: model.SHA256, State: datdomain.State(model.State),
		Games: model.Games, Entries: model.Entries, Tracks: datdomain.Tracks(model.Tracks), Reader: model.Reader, UpdatedAt: parseSQLTime(model.UpdatedAt),
	}
	if model.Error != nil {
		file.Error = *model.Error
	}
	if model.CreatedBy != nil {
		file.CreatedBy = *model.CreatedBy
	}
	if model.ImportedAt != nil {
		at := parseSQLTime(*model.ImportedAt)
		file.ImportedAt = &at
	}
	return file
}

// parseSQLTime reads a timestamp as either database returns it.
func parseSQLTime(value string) time.Time {
	for _, layout := range []string{sqlTimestampLayout, time.RFC3339Nano, "2006-01-02T15:04:05Z07:00"} {
		if at, err := time.Parse(layout, value); err == nil {
			return at.UTC()
		}
	}
	return time.Time{}
}

func (repositories *Repositories) CreateDATFile(ctx context.Context, file appdat.File) (appdat.File, error) {
	file.State = datdomain.StatePending
	if file.UpdatedAt.IsZero() {
		file.UpdatedAt = time.Now()
	}
	model := datFileModel(file)
	model.ID = 0
	if err := repositories.DB.WithContext(ctx).Create(&model).Error; err != nil {
		return appdat.File{}, databaseError("creating a DAT", err)
	}
	return datFileEntity(model), nil
}

func (repositories *Repositories) setDATState(ctx context.Context, id int64, state datdomain.State, operation string) error {
	if err := repositories.DB.WithContext(ctx).Model(&DATFileModel{}).Where("id = ?", id).
		Updates(map[string]any{"state": string(state), "updated_at": time.Now().UTC().Format(sqlTimestampLayout)}).Error; err != nil {
		return databaseError(operation, err)
	}
	return nil
}

func (repositories *Repositories) StartDATImport(ctx context.Context, id int64) error {
	return repositories.setDATState(ctx, id, datdomain.StateImporting, "starting a DAT import")
}

// joinRegions stores regions between commas, so a LIKE '%,USA,%' finds one.
func joinRegions(regions []string) string {
	if len(regions) == 0 {
		return ""
	}
	return "," + strings.Join(regions, ",") + ","
}

func (repositories *Repositories) AppendDATGames(ctx context.Context, fileID int64, games []appdat.ImportGame) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var fresh []DATGameModel
		var freshIndex []int
		for index, game := range games {
			if game.ID != 0 {
				continue
			}
			model := DATGameModel{
				DATFileID: fileID, Name: game.Game.Name, TitleKey: game.Game.TitleKey,
				Regions: joinRegions(game.Game.Regions), Flags: datdomain.JoinFlags(game.Game.Flags),
			}
			if game.Game.Parent != "" {
				model.ParentName = &game.Game.Parent
			}
			if game.Game.Disc > 0 {
				disc := game.Game.Disc
				model.Disc = &disc
			}
			fresh = append(fresh, model)
			freshIndex = append(freshIndex, index)
		}
		if len(fresh) > 0 {
			if err := tx.CreateInBatches(&fresh, datInsertBatch).Error; err != nil {
				return err
			}
			for position, index := range freshIndex {
				games[index].ID = fresh[position].ID
			}
		}
		var entries []DATEntryModel
		var serials []DATSerialModel
		for _, game := range games {
			for _, serial := range game.Game.Serials {
				serials = append(serials, DATSerialModel{DATFileID: fileID, Serial: serial, DATGameID: game.ID})
			}
			for _, entry := range game.Entries {
				entries = append(entries, DATEntryModel{
					DATGameID: game.ID, DATFileID: fileID, ROMName: entry.Name, Size: entry.Size,
					CRC32: entry.CRC32, MD5: entry.MD5, SHA1: entry.SHA1, Bad: entry.Bad,
				})
			}
		}
		if len(serials) > 0 {
			// A game listed again further on may repeat a serial.
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&serials, datInsertBatch).Error; err != nil {
				return err
			}
		}
		if len(entries) == 0 {
			return nil
		}
		return tx.CreateInBatches(&entries, datInsertBatch).Error
	})
	if err != nil {
		for index := range games {
			games[index].ID = 0
		}
		return databaseError("storing DAT games", err)
	}
	return nil
}

// ActivateDATFile swaps the DAT in: the platform's active DAT, if any, is retired and this one
// becomes active, in one transaction, so the platform never has two active DATs, nor none
// where it had one.
func (repositories *Repositories) ActivateDATFile(ctx context.Context, file appdat.File) error {
	now := time.Now().UTC().Format(sqlTimestampLayout)
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&DATFileModel{}).Where("platform = ? AND state = ? AND id <> ?", file.Platform, string(datdomain.StateActive), file.ID).
			Updates(map[string]any{"state": string(datdomain.StateRetired), "updated_at": now}).Error; err != nil {
			return err
		}
		if datActivateHook != nil {
			if err := datActivateHook(); err != nil {
				return err
			}
		}
		result := tx.Model(&DATFileModel{}).Where("id = ? AND state IN ?", file.ID, []string{string(datdomain.StateImporting), string(datdomain.StatePending)}).
			Updates(map[string]any{
				"state": string(datdomain.StateActive), "name": file.Name, "version": file.Version, "kind": string(file.Kind),
				"games": file.Games, "entries": file.Entries, "tracks": string(file.Tracks), "error": nil,
				"imported_at": now, "updated_at": now,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("the DAT is no longer being imported")
		}
		return nil
	})
	if err != nil {
		return databaseError("activating a DAT", err)
	}
	return nil
}

func (repositories *Repositories) FailDATFile(ctx context.Context, id int64, reason string) error {
	if err := repositories.DB.WithContext(ctx).Model(&DATFileModel{}).Where("id = ?", id).
		Updates(map[string]any{"state": string(datdomain.StateFailed), "error": reason, "updated_at": time.Now().UTC().Format(sqlTimestampLayout)}).Error; err != nil {
		return databaseError("failing a DAT", err)
	}
	return nil
}

func (repositories *Repositories) TouchDATFile(ctx context.Context, id int64) error {
	if err := repositories.DB.WithContext(ctx).Model(&DATFileModel{}).Where("id = ?", id).
		Update("updated_at", time.Now().UTC().Format(sqlTimestampLayout)).Error; err != nil {
		return databaseError("touching a DAT", err)
	}
	return nil
}

func (repositories *Repositories) DeleteDATFile(ctx context.Context, id int64) error {
	return repositories.setDATState(ctx, id, datdomain.StateRetired, "deleting a DAT")
}

// DeleteRetiredDATRows deletes the rows of retired and failed DATs, up to limit games with their
// files at a time, then the DAT rows themselves once they hold nothing. Failed DATs keep their
// row, with its reason, until a later DAT for the platform imports.
func (repositories *Repositories) DeleteRetiredDATRows(ctx context.Context, limit int) (int64, error) {
	db := repositories.DB.WithContext(ctx)
	gone := db.Model(&DATFileModel{}).Select("id").Where("state IN ?", []string{string(datdomain.StateRetired), string(datdomain.StateFailed)})
	var gameIDs []int64
	if err := db.Model(&DATGameModel{}).Where("dat_file_id IN (?)", gone).Order("id").Limit(limit).Pluck("id", &gameIDs).Error; err != nil {
		return 0, databaseError("finding retired DAT games", err)
	}
	var deleted int64
	if len(gameIDs) > 0 {
		err := db.Transaction(func(tx *gorm.DB) error {
			entries := tx.Where("dat_game_id IN ?", gameIDs).Delete(&DATEntryModel{})
			if entries.Error != nil {
				return entries.Error
			}
			if err := tx.Where("dat_game_id IN ?", gameIDs).Delete(&DATSerialModel{}).Error; err != nil {
				return err
			}
			games := tx.Where("id IN ?", gameIDs).Delete(&DATGameModel{})
			deleted = entries.RowsAffected + games.RowsAffected
			return games.Error
		})
		if err != nil {
			return 0, databaseError("deleting retired DAT games", err)
		}
		return deleted, nil
	}
	// Retired DATs are forgotten; a failed one stays, to show why, until its platform imports
	// another DAT.
	files := db.Where("state = ?", string(datdomain.StateRetired)).Delete(&DATFileModel{})
	if files.Error != nil {
		return 0, databaseError("deleting retired DATs", files.Error)
	}
	// Found first: MySQL refuses to delete from a table the same statement reads.
	var ids []int64
	if err := db.Model(&DATFileModel{}).
		Where("state = ? AND EXISTS (SELECT 1 FROM dat_file newer WHERE newer.platform = dat_file.platform AND newer.state = ? AND newer.id > dat_file.id)",
			string(datdomain.StateFailed), string(datdomain.StateActive)).Pluck("id", &ids).Error; err != nil {
		return 0, databaseError("finding superseded DATs", err)
	}
	if len(ids) == 0 {
		return files.RowsAffected, nil
	}
	superseded := db.Where("id IN ?", ids).Delete(&DATFileModel{})
	if superseded.Error != nil {
		return 0, databaseError("deleting superseded DATs", superseded.Error)
	}
	return files.RowsAffected + superseded.RowsAffected, nil
}

func (repositories *Repositories) CleanHalfImports(ctx context.Context) (int, error) {
	result := repositories.DB.WithContext(ctx).Model(&DATFileModel{}).
		Where("state IN ?", []string{string(datdomain.StatePending), string(datdomain.StateImporting)}).
		Where("source = ? OR state = ?", string(datdomain.SourceLibretro), string(datdomain.StateImporting)).
		Updates(map[string]any{"state": string(datdomain.StateFailed), "error": "the server stopped during the import", "updated_at": time.Now().UTC().Format(sqlTimestampLayout)})
	if result.Error != nil {
		return 0, databaseError("cleaning half-imported DATs", result.Error)
	}
	return int(result.RowsAffected), nil
}

func (repositories *Repositories) findDATFile(ctx context.Context, query *gorm.DB) (*appdat.File, error) {
	var models []DATFileModel
	if err := query.WithContext(ctx).Limit(1).Find(&models).Error; err != nil {
		return nil, databaseError("finding a DAT", err)
	}
	if len(models) == 0 {
		return nil, nil
	}
	file := datFileEntity(models[0])
	return &file, nil
}

func (repositories *Repositories) ActiveDAT(ctx context.Context, platform string) (*appdat.File, error) {
	return repositories.findDATFile(ctx, repositories.DB.Where("platform = ? AND state = ?", platform, string(datdomain.StateActive)).Order("id DESC"))
}

func (repositories *Repositories) FindDATFile(ctx context.Context, id int64) (*appdat.File, error) {
	return repositories.findDATFile(ctx, repositories.DB.Where("id = ?", id))
}

func (repositories *Repositories) NextPendingDAT(ctx context.Context) (*appdat.File, error) {
	return repositories.findDATFile(ctx, repositories.DB.Where("state = ?", string(datdomain.StatePending)).Order("id"))
}

// ListDATFiles lists the DATs that are not retired, by platform.
func (repositories *Repositories) ListDATFiles(ctx context.Context) ([]appdat.File, error) {
	var models []DATFileModel
	if err := repositories.DB.WithContext(ctx).Where("state <> ?", string(datdomain.StateRetired)).Order("platform, id").Find(&models).Error; err != nil {
		return nil, databaseError("listing DATs", err)
	}
	files := make([]appdat.File, len(models))
	for index, model := range models {
		files[index] = datFileEntity(model)
	}
	return files, nil
}

type datMatchRow struct {
	GameID   int64  `gorm:"column:game_id"`
	GameName string `gorm:"column:game_name"`
	Flags    string `gorm:"column:flags"`
	Regions  string `gorm:"column:regions"`
	Disc     *int   `gorm:"column:disc"`
	ROMName  string `gorm:"column:rom_name"`
	Size     int64  `gorm:"column:size"`
	CRC32    string `gorm:"column:crc32"`
	MD5      string `gorm:"column:md5"`
	SHA1     string `gorm:"column:sha1"`
	Bad      bool   `gorm:"column:bad"`
}

func (repositories *Repositories) findMatches(ctx context.Context, query *gorm.DB) ([]appdat.Match, error) {
	var rows []datMatchRow
	if err := query.WithContext(ctx).Table("dat_entry").
		Select("dat_game.id AS game_id, dat_game.name AS game_name, dat_game.flags, dat_game.regions, dat_game.disc, dat_entry.rom_name, dat_entry.size, dat_entry.crc32, dat_entry.md5, dat_entry.sha1, dat_entry.bad").
		Joins("JOIN dat_game ON dat_game.id = dat_entry.dat_game_id").
		Order("dat_game.name, dat_entry.id").Limit(1000).Scan(&rows).Error; err != nil {
		return nil, databaseError("matching DAT entries", err)
	}
	matches := make([]appdat.Match, len(rows))
	for index, row := range rows {
		matches[index] = appdat.Match{
			GameID: row.GameID, GameName: row.GameName, GameFlags: datdomain.SplitFlags(row.Flags), Regions: splitRegions(row.Regions),
			Entry: datdomain.Entry{Name: row.ROMName, Size: row.Size, CRC32: row.CRC32, MD5: row.MD5, SHA1: row.SHA1, Bad: row.Bad},
		}
		if row.Disc != nil {
			matches[index].Disc = *row.Disc
		}
	}
	return matches, nil
}

func (repositories *Repositories) FindEntriesBySHA1(ctx context.Context, fileID int64, sha1s []string) ([]appdat.Match, error) {
	var wanted []string
	for _, sha := range sha1s {
		if sha != "" {
			wanted = append(wanted, strings.ToLower(sha))
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	return repositories.findMatches(ctx, repositories.DB.Where("dat_entry.dat_file_id = ? AND dat_entry.sha1 IN ?", fileID, wanted))
}

func (repositories *Repositories) FindEntriesByCRC(ctx context.Context, fileID int64, crc32 string, size int64) ([]appdat.Match, error) {
	if crc32 == "" {
		return nil, nil
	}
	return repositories.findMatches(ctx, repositories.DB.Where("dat_entry.dat_file_id = ? AND dat_entry.crc32 = ? AND dat_entry.size = ?", fileID, strings.ToLower(crc32), size))
}

func (repositories *Repositories) FindGamesBySerial(ctx context.Context, fileID int64, serial string) ([]appdat.Match, error) {
	if serial == "" {
		return nil, nil
	}
	var models []DATGameModel
	games := repositories.DB.Model(&DATSerialModel{}).Select("dat_game_id").Where("dat_file_id = ? AND serial = ?", fileID, serial)
	if err := repositories.DB.WithContext(ctx).Where("id IN (?)", games).Order("name").Limit(1000).Find(&models).Error; err != nil {
		return nil, databaseError("finding DAT games by serial", err)
	}
	matches := make([]appdat.Match, len(models))
	for index, model := range models {
		matches[index] = appdat.Match{GameID: model.ID, GameName: model.Name, GameFlags: datdomain.SplitFlags(model.Flags), Regions: splitRegions(model.Regions)}
		if model.Disc != nil {
			matches[index].Disc = *model.Disc
		}
	}
	return matches, nil
}

func (repositories *Repositories) GameEntries(ctx context.Context, gameID int64) ([]datdomain.Entry, error) {
	var models []DATEntryModel
	if err := repositories.DB.WithContext(ctx).Where("dat_game_id = ?", gameID).Order("id").Find(&models).Error; err != nil {
		return nil, databaseError("reading a DAT game's files", err)
	}
	entries := make([]datdomain.Entry, len(models))
	for index, model := range models {
		entries[index] = datdomain.Entry{Name: model.ROMName, Size: model.Size, CRC32: model.CRC32, MD5: model.MD5, SHA1: model.SHA1, Bad: model.Bad}
	}
	return entries, nil
}

func (repositories *Repositories) VerifiableFile(ctx context.Context, romFileID string) (*appdat.VerifiableFile, error) {
	db := repositories.DB.WithContext(ctx)
	var files []ROMFileModel
	if err := db.Where("id = ?", romFileID).Limit(1).Find(&files).Error; err != nil {
		return nil, databaseError("loading a ROM file to verify", err)
	}
	if len(files) == 0 {
		return nil, nil
	}
	var roms []ROMModel
	discs := repositories.DB.Model(&ROMDiscModel{}).Select("rom_id").Where("rom_file_id = ?", romFileID)
	if err := db.Where("rom_file_id = ? OR id IN (?)", romFileID, discs).Order("id").Limit(1).Find(&roms).Error; err != nil {
		return nil, databaseError("finding a ROM file's ROM", err)
	}
	if len(roms) == 0 {
		return nil, nil
	}
	model := files[0]
	file := &appdat.VerifiableFile{
		ID: model.ID, ROMID: roms[0].ID, ROMTitle: roms[0].Title, IdentifiedBy: roms[0].IdentifiedBy, Platform: strings.ToLower(roms[0].Platform), Format: model.Format,
		StoragePath: model.StoragePath, Size: int64(model.Size), SHA1: strings.ToLower(model.SHA1), CRC32: strings.ToLower(model.CRC32),
	}
	if model.HeaderlessSHA1 != nil {
		file.HeaderlessSHA1 = *model.HeaderlessSHA1
	}
	if model.HeaderlessCRC32 != nil {
		file.HeaderlessCRC32 = *model.HeaderlessCRC32
	}
	if model.DiscSerial != nil {
		file.Serial = &romdomain.DiscSerial{Platform: textOrEmpty(model.DiscSerialPlatform), Serial: *model.DiscSerial, XISO: model.DiscXISO != nil && *model.DiscXISO}
	}
	if model.DATStatus != nil {
		file.Status = datdomain.Status(*model.DATStatus)
	}
	if model.DATGame != nil {
		file.Game = *model.DATGame
	}
	if model.DATFlags != nil {
		file.Flags = datdomain.SplitFlags(*model.DATFlags)
	}
	var names []string
	// Every ROM has a disc row; only a disc's has a name.
	if err := db.Model(&ROMDiscModel{}).Where("rom_file_id = ? AND filename <> ''", romFileID).Limit(1).Pluck("filename", &names).Error; err != nil {
		return nil, databaseError("finding a disc's name", err)
	}
	if len(names) == 0 {
		if err := db.Model(&UploadModel{}).Where("rom_id = ?", roms[0].ID).Order("id").Limit(1).Pluck("original_filename", &names).Error; err != nil {
			return nil, databaseError("finding a ROM file's name", err)
		}
	}
	if len(names) > 0 {
		file.Filename = names[0]
	}
	var tracks []DiscTrackModel
	if err := db.Where("rom_file_id = ?", romFileID).Order("number").Find(&tracks).Error; err != nil {
		return nil, databaseError("loading a disc's tracks", err)
	}
	for _, track := range tracks {
		file.Tracks = append(file.Tracks, appdat.Track{Number: track.Number, Mode: track.Mode, Size: track.Size, SHA1: strings.ToLower(track.SHA1), CRC32: strings.ToLower(track.CRC32)})
	}
	return file, nil
}

func (repositories *Repositories) IdentifyROMFromDAT(ctx context.Context, romID string, identity appdat.DATIdentity) (bool, error) {
	updates := map[string]any{
		"platform": identity.Platform, "title": identity.Title,
		"identified_by": romdomain.IdentifiedByDAT, "confidence": identity.Confidence,
	}
	if identity.Region != "" {
		updates["region"] = identity.Region
	}
	result := repositories.DB.WithContext(ctx).Model(&ROMModel{}).
		Where("id = ? AND identified_by = ?", romID, romdomain.IdentifiedByFilename).Updates(updates)
	if result.Error != nil {
		return false, databaseError("naming a ROM after its DAT game", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (repositories *Repositories) MoveGuessedROM(ctx context.Context, romID, platform string) (bool, error) {
	result := repositories.DB.WithContext(ctx).Model(&ROMModel{}).
		Where("id = ? AND identified_by = ? AND platform <> ?", romID, romdomain.IdentifiedByFilename, platform).Update("platform", platform)
	if result.Error != nil {
		return false, databaseError("moving a ROM to its disc's platform", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (repositories *Repositories) ROMFileIDs(ctx context.Context, romID string) ([]string, error) {
	db := repositories.DB.WithContext(ctx)
	var ids []string
	if err := db.Model(&ROMDiscModel{}).Where("rom_id = ?", romID).Order("number").Pluck("rom_file_id", &ids).Error; err != nil {
		return nil, databaseError("listing a ROM's files", err)
	}
	if len(ids) == 0 {
		if err := db.Model(&ROMModel{}).Where("id = ?", romID).Pluck("rom_file_id", &ids).Error; err != nil {
			return nil, databaseError("finding a ROM's file", err)
		}
	}
	return ids, nil
}

func (repositories *Repositories) SaveVerification(ctx context.Context, verification appdat.Verification) error {
	updates := map[string]any{
		"dat_status": string(verification.Status), "dat_game": nil, "dat_flags": nil, "dat_file_id": nil,
		"verified_at": verification.At.UTC().Format(sqlTimestampLayout),
	}
	if verification.Game != "" {
		updates["dat_game"] = verification.Game
	}
	if len(verification.Flags) > 0 {
		updates["dat_flags"] = datdomain.JoinFlags(verification.Flags)
	}
	if verification.DATFileID != 0 {
		updates["dat_file_id"] = verification.DATFileID
	}
	if verification.HeaderlessSHA1 != "" {
		updates["headerless_sha1"] = verification.HeaderlessSHA1
		updates["headerless_crc32"] = verification.HeaderlessCRC32
	}
	if verification.Serial != nil {
		updates["disc_serial"], updates["disc_serial_platform"] = verification.Serial.Serial, verification.Serial.Platform
		updates["disc_xiso"] = verification.Serial.XISO
	}
	if err := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Where("id = ?", verification.ROMFileID).Updates(updates).Error; err != nil {
		return databaseError("saving a verification", err)
	}
	return nil
}

func (repositories *Repositories) ROMFilesForPlatform(ctx context.Context, platform, after string, limit int) ([]string, error) {
	key := strings.ToLower(platform)
	db := repositories.DB.WithContext(ctx)
	single := repositories.DB.Model(&ROMModel{}).Select("rom_file_id").Where("platform_key = ?", key)
	discs := repositories.DB.Table("rom_disc").Select("rom_disc.rom_file_id").Joins("JOIN rom ON rom.id = rom_disc.rom_id").Where("rom.platform_key = ?", key)
	var ids []string
	if err := db.Model(&ROMFileModel{}).Where("(id IN (?) OR id IN (?)) AND id > ?", single, discs, after).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}}).Limit(limit).Pluck("id", &ids).Error; err != nil {
		return nil, databaseError("listing a platform's ROM files", err)
	}
	return ids, nil
}

func (repositories *Repositories) UncheckedROMFiles(ctx context.Context, after string, limit int) ([]string, error) {
	single := repositories.DB.Model(&ROMModel{}).Select("rom_file_id")
	discs := repositories.DB.Table("rom_disc").Select("rom_file_id")
	var ids []string
	if err := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).
		Where("dat_status IS NULL AND (id IN (?) OR id IN (?)) AND id > ?", single, discs, after).
		Order(clause.OrderByColumn{Column: clause.Column{Name: "id"}}).Limit(limit).Pluck("id", &ids).Error; err != nil {
		return nil, databaseError("listing ROM files never checked against a DAT", err)
	}
	return ids, nil
}

func (repositories *Repositories) PlatformsInUse(ctx context.Context) ([]string, error) {
	var platforms []string
	if err := repositories.DB.WithContext(ctx).Model(&ROMModel{}).Distinct("platform_key").Order("platform_key").Pluck("platform_key", &platforms).Error; err != nil {
		return nil, databaseError("listing platforms in use", err)
	}
	return platforms, nil
}

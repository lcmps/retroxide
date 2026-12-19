package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"gorm.io/gorm"
)

// SaveDisc records a ROM file's format, disc identity, and tracks, replacing any tracks it had.
// A disc identity another file already has is reported as a conflict.
func (repositories *Repositories) SaveDisc(ctx context.Context, romFileID string, format romdomain.FileFormat, identity *string, tracks []romdomain.DiscTrack) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("rom_file_id = ?", romFileID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		if len(tracks) > 0 {
			models := make([]DiscTrackModel, len(tracks))
			for index, track := range tracks {
				models[index] = discTrackModel(romFileID, track)
			}
			if err := tx.Create(&models).Error; err != nil {
				return err
			}
		}
		result := tx.Model(&ROMFileModel{}).Where("id = ?", romFileID).
			Updates(map[string]any{"format": string(format), "disc_identity": identity})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fault.NotFound()
		}
		return nil
	})
	if isUniqueViolation(err) {
		return fault.Conflict()
	}
	var appError *fault.Error
	if err != nil && !errors.As(err, &appError) {
		return databaseError("saving disc", err)
	}
	return err
}

// FindDiscTracks returns a ROM file's tracks in order; none for a file that is not a disc.
func (repositories *Repositories) FindDiscTracks(ctx context.Context, romFileID string) ([]romdomain.DiscTrack, error) {
	var models []DiscTrackModel
	if err := repositories.DB.WithContext(ctx).Where("rom_file_id = ?", romFileID).Order("number").Find(&models).Error; err != nil {
		return nil, databaseError("finding disc tracks", err)
	}
	tracks := make([]romdomain.DiscTrack, 0, len(models))
	for _, model := range models {
		track, err := discTrackEntity(model)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, track)
	}
	return tracks, nil
}

// FindROMFilesByIDs returns the stored files with the given IDs, keyed by ID; missing IDs are
// absent.
func (repositories *Repositories) FindROMFilesByIDs(ctx context.Context, ids []string) (map[string]romdomain.ROMFile, error) {
	files := make(map[string]romdomain.ROMFile, len(ids))
	if len(ids) == 0 {
		return files, nil
	}
	var models []ROMFileModel
	if err := repositories.DB.WithContext(ctx).Where("id IN ?", ids).Find(&models).Error; err != nil {
		return nil, databaseError("finding rom files by id", err)
	}
	for _, model := range models {
		file, err := romFileEntity(model)
		if err != nil {
			return nil, err
		}
		files[model.ID] = file
	}
	return files, nil
}

// FindDiscTracksByFileIDs returns the tracks of each of the given files in number order, keyed
// by file ID; a file that is not a disc has none.
func (repositories *Repositories) FindDiscTracksByFileIDs(ctx context.Context, ids []string) (map[string][]romdomain.DiscTrack, error) {
	tracks := make(map[string][]romdomain.DiscTrack, len(ids))
	if len(ids) == 0 {
		return tracks, nil
	}
	var models []DiscTrackModel
	if err := repositories.DB.WithContext(ctx).Where("rom_file_id IN ?", ids).Order("rom_file_id, number").Find(&models).Error; err != nil {
		return nil, databaseError("finding disc tracks by file id", err)
	}
	for _, model := range models {
		track, err := discTrackEntity(model)
		if err != nil {
			return nil, err
		}
		tracks[model.ROMFileID] = append(tracks[model.ROMFileID], track)
	}
	return tracks, nil
}

// FindROMFileByDiscIdentity returns the file holding the disc with identity, if any.
func (repositories *Repositories) FindROMFileByDiscIdentity(ctx context.Context, identity string) (*romdomain.ROMFile, error) {
	model, err := takeOne[ROMFileModel](repositories.DB.WithContext(ctx).Where("disc_identity = ?", identity), "finding rom file by disc identity")
	return mapOptional(model, err, romFileEntity)
}

// SetCHDCheck records how a CHD compares with the hashes stored in it.
func (repositories *Repositories) SetCHDCheck(ctx context.Context, romFileID string, check romdomain.CHDCheck) error {
	if err := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Where("id = ?", romFileID).Update("chd_check", string(check)).Error; err != nil {
		return databaseError("recording a CHD check", err)
	}
	return nil
}

// SetCompressRequested asks for (or stops asking for) a disc to be compressed to CHD.
func (repositories *Repositories) SetCompressRequested(ctx context.Context, romFileID string, requested bool) error {
	updates := map[string]any{"compress_requested": requested}
	if requested {
		// Asking again starts afresh: the last failure no longer describes the disc.
		updates["compress_failed_reason"], updates["compress_failed_at"] = nil, nil
	}
	if err := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Where("id = ?", romFileID).Updates(updates).Error; err != nil {
		return databaseError("requesting compression", err)
	}
	return nil
}

// SetCompressionFailed drops a disc's compression request and records why it failed.
func (repositories *Repositories) SetCompressionFailed(ctx context.Context, romFileID, reason string, at time.Time) error {
	updates := map[string]any{"compress_requested": false, "compress_failed_reason": reason, "compress_failed_at": sqlTimestamp(at)}
	if err := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Where("id = ?", romFileID).Updates(updates).Error; err != nil {
		return databaseError("recording a failed compression", err)
	}
	return nil
}

// ClearCompressionFailures forgets the failures of the given files, or of every file when ids
// is nil, and returns how many it cleared.
func (repositories *Repositories) ClearCompressionFailures(ctx context.Context, ids []string) (int64, error) {
	query := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Where("compress_failed_reason IS NOT NULL")
	if ids != nil {
		if len(ids) == 0 {
			return 0, nil
		}
		query = query.Where("id IN ?", ids)
	}
	result := query.Updates(map[string]any{"compress_failed_reason": nil, "compress_failed_at": nil})
	if result.Error != nil {
		return 0, databaseError("clearing failed compressions", result.Error)
	}
	return result.RowsAffected, nil
}

// ListCompressionRequests returns up to limit discs kept as tracks, files kept as uploaded (ISO
// images), or CHDs, that were asked to be compressed, oldest ID first.
func (repositories *Repositories) ListCompressionRequests(ctx context.Context, limit int) ([]romdomain.ROMFile, error) {
	var models []ROMFileModel
	query := repositories.DB.WithContext(ctx).Where("format IN ? AND compress_requested = ?", compressibleFormats, true)
	if err := query.Order("id").Limit(limit).Find(&models).Error; err != nil {
		return nil, databaseError("listing compression requests", err)
	}
	files := make([]romdomain.ROMFile, 0, len(models))
	for _, model := range models {
		file, err := romFileEntity(model)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// ListROMFilesByFormat returns up to limit files stored in format, oldest ID first.
func (repositories *Repositories) ListROMFilesByFormat(ctx context.Context, format romdomain.FileFormat, limit int) ([]romdomain.ROMFile, error) {
	var models []ROMFileModel
	if err := repositories.DB.WithContext(ctx).Where("format = ?", string(format)).Order("id").Limit(limit).Find(&models).Error; err != nil {
		return nil, databaseError("listing rom files by format", err)
	}
	files := make([]romdomain.ROMFile, 0, len(models))
	for _, model := range models {
		file, err := romFileEntity(model)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// compressedCheck is the check of a CHD this server made: it replaces a disc only after being read
// back whole and compared with it.
const compressedCheck = string(romdomain.CHDCheckOK)

// ReplaceROMFileContent points a ROM file at new stored content (a disc compressed to CHD),
// with its hashes and format, and forgets its tracks' separate files. The ROM file keeps its
// ID, so ROMs and uploads referring to it are unaffected.
func (repositories *Repositories) ReplaceROMFileContent(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ROMFileModel{}).Where("id = ?", romFileID).Updates(map[string]any{
			"sha256": hash.SHA256, "sha1": hash.SHA1, "md5": hash.MD5, "crc32": hash.CRC32,
			"size": size, "storage_path": storagePath, "format": string(format), "compress_requested": false,
			"chd_check": compressedCheck,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fault.NotFound()
		}
		return tx.Model(&DiscTrackModel{}).Where("rom_file_id = ?", romFileID).Update("storage_path", nil).Error
	})
	if isUniqueViolation(err) {
		return fault.Conflict()
	}
	var appError *fault.Error
	if err != nil && !errors.As(err, &appError) {
		return databaseError("replacing rom file content", err)
	}
	return err
}

// ReplaceROMFileDisc points a ROM file at new stored content in format (an ISO compressed to a
// DVD CHD) with its hashes, and records its disc identity and tracks, in one transaction. The
// ROM file keeps its ID, so ROMs and uploads referring to it are unaffected. A disc identity
// another file already has is reported as a conflict.
func (repositories *Repositories) ReplaceROMFileDisc(ctx context.Context, romFileID string, hash romdomain.ROMHash, size uint64, storagePath string, format romdomain.FileFormat, identity string, tracks []romdomain.DiscTrack) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&ROMFileModel{}).Where("id = ?", romFileID).Updates(map[string]any{
			"sha256": hash.SHA256, "sha1": hash.SHA1, "md5": hash.MD5, "crc32": hash.CRC32,
			"size": size, "storage_path": storagePath, "format": string(format),
			"disc_identity": identity, "compress_requested": false, "chd_check": compressedCheck,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fault.NotFound()
		}
		if err := tx.Where("rom_file_id = ?", romFileID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		if len(tracks) == 0 {
			return nil
		}
		models := make([]DiscTrackModel, len(tracks))
		for index, track := range tracks {
			models[index] = discTrackModel(romFileID, track)
		}
		return tx.Create(&models).Error
	})
	if isUniqueViolation(err) {
		return fault.Conflict()
	}
	var appError *fault.Error
	if err != nil && !errors.As(err, &appError) {
		return databaseError("replacing rom file disc", err)
	}
	return err
}

// FindROMFilePlatform returns the platform of a ROM using the file, as its own file or as one
// of a title's discs (the oldest ROM, should several), or "" when no ROM does.
func (repositories *Repositories) FindROMFilePlatform(ctx context.Context, romFileID string) (string, error) {
	var platforms []string
	discs := repositories.DB.Model(&ROMDiscModel{}).Select("rom_id").Where("rom_file_id = ?", romFileID)
	if err := repositories.DB.WithContext(ctx).Model(&ROMModel{}).
		Where("rom_file_id = ? OR id IN (?)", romFileID, discs).
		Order("id").Limit(1).Pluck("platform", &platforms).Error; err != nil {
		return "", databaseError("finding a rom file's platform", err)
	}
	if len(platforms) == 0 {
		return "", nil
	}
	return platforms[0], nil
}

func discTrackModel(romFileID string, track romdomain.DiscTrack) DiscTrackModel {
	return DiscTrackModel{
		ROMFileID: romFileID, Number: track.Number, Mode: track.Mode, SectorBytes: track.SectorBytes,
		Frames: track.Frames, Pregap: track.Pregap, PregapStored: track.PregapStored, Postgap: track.Postgap,
		Size: track.Size, SHA256: track.Hash.SHA256, SHA1: track.Hash.SHA1, MD5: track.Hash.MD5, CRC32: track.Hash.CRC32,
		Filename: track.Filename, StoragePath: track.StoragePath,
	}
}

func discTrackEntity(model DiscTrackModel) (romdomain.DiscTrack, error) {
	hash, err := romdomain.NewROMHash(model.SHA256, model.SHA1, model.MD5, model.CRC32)
	if err != nil {
		return romdomain.DiscTrack{}, fault.Internal(err)
	}
	return romdomain.DiscTrack{
		Number: model.Number, Mode: model.Mode, SectorBytes: model.SectorBytes, Frames: model.Frames,
		Pregap: model.Pregap, PregapStored: model.PregapStored, Postgap: model.Postgap, Size: model.Size,
		Hash: hash, Filename: model.Filename, StoragePath: model.StoragePath,
	}, nil
}

// DeleteUnusedROMFile forgets a stored file (and its disc tracks) no ROM or BIOS uses; its
// content is left for the storage sweep. A file in use is kept.
func (repositories *Repositories) DeleteUnusedROMFile(ctx context.Context, romFileID string) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		games, bios, err := fileUses(tx, romFileID, "")
		if err != nil || games > 0 || bios > 0 {
			return err
		}
		if err := tx.Where("rom_file_id = ?", romFileID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", romFileID).Delete(&ROMFileModel{}).Error
	})
	if err != nil {
		return databaseError("deleting unused rom file", err)
	}
	return nil
}

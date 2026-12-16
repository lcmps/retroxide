package persistence

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	storagedomain "github.com/lcmps/retroxide/domain/storage"
)

// ListVolumes returns every volume, retired ones included, in placement order.
func (repositories *Repositories) ListVolumes(ctx context.Context) ([]storagedomain.Volume, error) {
	var models []StorageVolumeModel
	if err := repositories.DB.WithContext(ctx).Order("position ASC, id ASC").Find(&models).Error; err != nil {
		return nil, databaseError("listing storage volumes", err)
	}
	volumes := make([]storagedomain.Volume, 0, len(models))
	for _, model := range models {
		createdAt, err := parseSQLTimestamp(model.CreatedAt)
		if err != nil {
			return nil, databaseError("reading storage volume", err)
		}
		updatedAt, err := parseSQLTimestamp(model.UpdatedAt)
		if err != nil {
			return nil, databaseError("reading storage volume", err)
		}
		volumes = append(volumes, storagedomain.Volume{
			ID: model.ID, Name: model.Name, Path: model.Path, Position: model.Position, State: storagedomain.State(model.State),
			Reserve: model.ReserveBytes, CreatedAt: createdAt, UpdatedAt: updatedAt,
		})
	}
	return volumes, nil
}

// SaveVolumes creates or replaces the volumes, all in one transaction, so a reordering never
// shows half done.
func (repositories *Repositories) SaveVolumes(ctx context.Context, volumes ...storagedomain.Volume) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, volume := range volumes {
			model := StorageVolumeModel{
				ID: volume.ID, Name: volume.Name, Path: volume.Path, Position: volume.Position, State: string(volume.State),
				ReserveBytes: volume.Reserve, CreatedAt: volume.CreatedAt.UTC().Format(sqlTimestampLayout),
				UpdatedAt: volume.UpdatedAt.UTC().Format(sqlTimestampLayout),
			}
			if err := tx.Save(&model).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return databaseError("saving storage volumes", err)
	}
	return nil
}

// PlaceObject records that key is stored on volumeID. A key on the main volume needs no row, so
// placing one there removes its row.
func (repositories *Repositories) PlaceObject(ctx context.Context, key, volumeID string, size int64) error {
	db := repositories.DB.WithContext(ctx)
	if volumeID == storagedomain.MainVolumeID {
		if err := db.Where("storage_key = ?", key).Delete(&StorageObjectModel{}).Error; err != nil {
			return databaseError("placing stored file", err)
		}
		return nil
	}
	model := StorageObjectModel{Key: key, VolumeID: volumeID, Size: size, PlacedAt: time.Now().UTC().Format(sqlTimestampLayout)}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "storage_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"volume_id", "size", "pending_delete", "placed_at"}),
	}).Create(&model).Error; err != nil {
		return databaseError("placing stored file", err)
	}
	return nil
}

// FindObjectVolume returns where key is recorded to be, or nil when it has no row (and so is on
// the main volume).
func (repositories *Repositories) FindObjectVolume(ctx context.Context, key string) (*storagedomain.Placement, error) {
	var model StorageObjectModel
	err := repositories.DB.WithContext(ctx).Where("storage_key = ?", key).Take(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, databaseError("finding stored file", err)
	}
	return &storagedomain.Placement{VolumeID: model.VolumeID, PendingDelete: model.PendingDelete}, nil
}

// DeleteObject forgets key's placement.
func (repositories *Repositories) DeleteObject(ctx context.Context, key string) error {
	if err := repositories.DB.WithContext(ctx).Where("storage_key = ?", key).Delete(&StorageObjectModel{}).Error; err != nil {
		return databaseError("forgetting stored file", err)
	}
	return nil
}

// MarkPendingDelete records that key, on an offline volume, is to be deleted once the volume is
// back.
func (repositories *Repositories) MarkPendingDelete(ctx context.Context, key, volumeID string) error {
	model := StorageObjectModel{Key: key, VolumeID: volumeID, PendingDelete: true, PlacedAt: time.Now().UTC().Format(sqlTimestampLayout)}
	if err := repositories.DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "storage_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"volume_id", "pending_delete"}),
	}).Create(&model).Error; err != nil {
		return databaseError("queueing stored file deletion", err)
	}
	return nil
}

// PendingDeletes returns up to limit keys waiting to be deleted from volumeID.
func (repositories *Repositories) PendingDeletes(ctx context.Context, volumeID string, limit int) ([]string, error) {
	var keys []string
	if err := repositories.DB.WithContext(ctx).Model(&StorageObjectModel{}).
		Where("volume_id = ? AND pending_delete = ?", volumeID, true).Order("storage_key ASC").Limit(limit).
		Pluck("storage_key", &keys).Error; err != nil {
		return nil, databaseError("listing pending deletions", err)
	}
	return keys, nil
}

// ObjectsOnVolume returns up to limit files recorded on volumeID with keys after afterKey, in
// key order, leaving out those waiting to be deleted.
func (repositories *Repositories) ObjectsOnVolume(ctx context.Context, volumeID, afterKey string, limit int) ([]storagedomain.Object, error) {
	var models []StorageObjectModel
	if err := repositories.DB.WithContext(ctx).Where("volume_id = ? AND storage_key > ? AND pending_delete = ?", volumeID, afterKey, false).
		Order("storage_key ASC").Limit(limit).Find(&models).Error; err != nil {
		return nil, databaseError("listing stored files", err)
	}
	objects := make([]storagedomain.Object, len(models))
	for index, model := range models {
		objects[index] = storagedomain.Object{Key: model.Key, Size: model.Size}
	}
	return objects, nil
}

// CountObjectsOnVolume returns how many files, and bytes, are recorded on volumeID, those
// waiting to be deleted included.
func (repositories *Repositories) CountObjectsOnVolume(ctx context.Context, volumeID string) (files, bytes int64, err error) {
	var row struct {
		Files int64
		Bytes *int64
	}
	if err := repositories.DB.WithContext(ctx).Model(&StorageObjectModel{}).Select("COUNT(*) AS files, SUM(size) AS bytes").
		Where("volume_id = ?", volumeID).Scan(&row).Error; err != nil {
		return 0, 0, databaseError("counting stored files", err)
	}
	if row.Bytes != nil {
		bytes = *row.Bytes
	}
	return row.Files, bytes, nil
}

// imageColumns hold storage keys of images; the other storage path columns hold ROM content
// (files, sheets and tracks) or uploads in progress.
var imageColumns = map[string]bool{"cover_art_path": true, "cover_thumb_path": true, "title_screen_path": true, "screenshot_path": true}

// ClassifyStorageKeys says what each of keys is kept for: ROM content, an image, or neither
// (uploads in progress, and files nothing references).
func (repositories *Repositories) ClassifyStorageKeys(ctx context.Context, keys []string) (map[string]string, error) {
	kinds := make(map[string]string, len(keys))
	for start := 0; start < len(keys); start += referenceBatchSize {
		batch := keys[start:min(start+referenceBatchSize, len(keys))]
		for _, column := range storagePathColumns {
			if column[0] == "upload_part" {
				continue
			}
			var found []string
			if err := repositories.DB.WithContext(ctx).Table(column[0]).Where(column[1]+" IN ?", batch).
				Distinct(column[1]).Pluck(column[1], &found).Error; err != nil {
				return nil, databaseError("classifying stored files", err)
			}
			kind := storagedomain.KindROM
			if imageColumns[column[1]] {
				kind = storagedomain.KindImage
			}
			for _, key := range found {
				// A file used both ways (never in practice) counts as ROM content.
				if kinds[key] != storagedomain.KindROM {
					kinds[key] = kind
				}
			}
		}
	}
	for _, key := range keys {
		if kinds[key] == "" {
			kinds[key] = storagedomain.KindOther
		}
	}
	return kinds, nil
}

// StorageByPlatform returns how much the ROM files of each platform take, largest first. A file
// shared by ROMs of one platform counts once; the discs of multi-disc ROMs count too, and a disc
// kept as separate tracks counts its tracks.
func (repositories *Repositories) StorageByPlatform(ctx context.Context) ([]storagedomain.PlatformUsage, error) {
	var rows []struct {
		Platform string
		Bytes    int64
		Files    int64
	}
	err := repositories.DB.WithContext(ctx).Raw(`SELECT u.platform AS platform,
	SUM(f.size + COALESCE((SELECT SUM(t.size) FROM disc_track t WHERE t.rom_file_id = f.id AND t.storage_path IS NOT NULL), 0)) AS bytes,
	COUNT(*) AS files
FROM (SELECT rom_file_id, platform FROM rom UNION SELECT d.rom_file_id, r.platform FROM rom_disc d JOIN rom r ON r.id = d.rom_id) u
JOIN rom_file f ON f.id = u.rom_file_id
GROUP BY u.platform ORDER BY bytes DESC, platform ASC`).Scan(&rows).Error
	if err != nil {
		return nil, databaseError("measuring storage by platform", err)
	}
	usage := make([]storagedomain.PlatformUsage, len(rows))
	for index, row := range rows {
		usage[index] = storagedomain.PlatformUsage{Platform: row.Platform, Bytes: row.Bytes, Files: row.Files}
	}
	return usage, nil
}

// SaveSample records a day's measurement of a volume, replacing an earlier one of that day.
func (repositories *Repositories) SaveSample(ctx context.Context, sample storagedomain.Sample) error {
	model := StorageSampleModel{
		Day: sample.Day, VolumeID: sample.VolumeID, TotalBytes: sample.Total, FreeBytes: sample.Free,
		ROMBytes: sample.ROM, ImageBytes: sample.Image, OtherBytes: sample.Other,
	}
	if err := repositories.DB.WithContext(ctx).Save(&model).Error; err != nil {
		return databaseError("saving storage sample", err)
	}
	return nil
}

// Samples returns the measurements from sinceDay (YYYY-MM-DD) on, oldest first.
func (repositories *Repositories) Samples(ctx context.Context, sinceDay string) ([]storagedomain.Sample, error) {
	var models []StorageSampleModel
	if err := repositories.DB.WithContext(ctx).Where("day >= ?", sinceDay).Order("day ASC, volume_id ASC").Find(&models).Error; err != nil {
		return nil, databaseError("reading storage samples", err)
	}
	samples := make([]storagedomain.Sample, len(models))
	for index, model := range models {
		samples[index] = storagedomain.Sample{
			Day: model.Day, VolumeID: model.VolumeID, Total: model.TotalBytes, Free: model.FreeBytes,
			ROM: model.ROMBytes, Image: model.ImageBytes, Other: model.OtherBytes,
		}
	}
	return samples, nil
}

// PruneSamples deletes measurements from before beforeDay.
func (repositories *Repositories) PruneSamples(ctx context.Context, beforeDay string) (int64, error) {
	result := repositories.DB.WithContext(ctx).Where("day < ?", beforeDay).Delete(&StorageSampleModel{})
	if result.Error != nil {
		return 0, databaseError("pruning storage samples", result.Error)
	}
	return result.RowsAffected, nil
}

// ObjectVolumes returns the recorded volume of each of keys that has a record; keys without one
// are on the main volume.
func (repositories *Repositories) ObjectVolumes(ctx context.Context, keys []string) (map[string]string, error) {
	volumes := make(map[string]string)
	for start := 0; start < len(keys); start += referenceBatchSize {
		batch := keys[start:min(start+referenceBatchSize, len(keys))]
		var models []StorageObjectModel
		if err := repositories.DB.WithContext(ctx).Where("storage_key IN ?", batch).Find(&models).Error; err != nil {
			return nil, databaseError("finding stored files", err)
		}
		for _, model := range models {
			volumes[model.Key] = model.VolumeID
		}
	}
	return volumes, nil
}

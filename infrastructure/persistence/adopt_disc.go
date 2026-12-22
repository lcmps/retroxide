package persistence

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// AdoptDiscFile makes the stored content of the new file sourceID, a CHD just uploaded and used
// by nothing, the content of targetID, the same disc stored before, and forgets sourceID. Its
// hashes, size and format follow, and its check is the one the upload passed. A target kept as
// tracks keeps its track rows, without their files, as when it is compressed; given tracks
// replace the target's own, with identity, as for an ISO. All of it happens at once.
func (repositories *Repositories) AdoptDiscFile(ctx context.Context, targetID, sourceID string, format romdomain.FileFormat, identity *string, tracks []romdomain.DiscTrack) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var source ROMFileModel
		if err := tx.Where("id = ?", sourceID).Take(&source).Error; err != nil {
			return err
		}
		if games, bios, err := fileUses(tx, sourceID, ""); err != nil {
			return err
		} else if games > 0 || bios > 0 {
			return fault.Conflict()
		}
		if err := tx.Where("rom_file_id = ?", sourceID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", sourceID).Delete(&ROMFileModel{}).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"sha256": source.SHA256, "sha1": source.SHA1, "md5": source.MD5, "crc32": source.CRC32,
			"size": source.Size, "storage_path": source.StoragePath, "format": string(format),
			"compress_requested": false, "chd_check": source.CHDCheck,
		}
		if identity != nil {
			updates["disc_identity"] = *identity
		}
		result := tx.Model(&ROMFileModel{}).Where("id = ?", targetID).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return fault.NotFound()
		}
		if tracks == nil {
			return tx.Model(&DiscTrackModel{}).Where("rom_file_id = ?", targetID).Update("storage_path", nil).Error
		}
		if err := tx.Where("rom_file_id = ?", targetID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		models := make([]DiscTrackModel, len(tracks))
		for index, track := range tracks {
			models[index] = discTrackModel(targetID, track)
		}
		return tx.Create(&models).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fault.NotFound()
	}
	if isUniqueViolation(err) {
		return fault.Conflict()
	}
	if _, ok := errors.AsType[*fault.Error](err); err != nil && !ok {
		return databaseError("adopting an uploaded disc", err)
	}
	return err
}

package persistence

import (
	"context"

	"gorm.io/gorm"
)

// The tests clean up the ROMs and files they make with these; the application deletes ROMs with
// HardDeleteROM, which also removes what they stored.

func (repositories *Repositories) DeleteROM(ctx context.Context, romID string) error {
	return repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("rom_id = ?", romID).Delete(&ROMDiscModel{}).Error; err != nil {
			return databaseError("deleting rom discs", err)
		}
		return expectDeleted(tx.Where("id = ?", romID).Delete(&ROMModel{}), "deleting rom")
	})
}

func (repositories *Repositories) DeleteROMFile(ctx context.Context, romFileID string) error {
	return expectDeleted(repositories.DB.WithContext(ctx).Where("id = ?", romFileID).Delete(&ROMFileModel{}), "deleting rom file")
}

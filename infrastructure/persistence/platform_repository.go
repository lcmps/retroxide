package persistence

import (
	"context"

	"gorm.io/gorm"
)

func (repositories *Repositories) StoredPlatforms(ctx context.Context) ([]string, error) {
	var platforms []string
	if err := repositories.DB.WithContext(ctx).Model(&ROMModel{}).Distinct("platform").Order("platform").Pluck("platform", &platforms).Error; err != nil {
		return nil, databaseError("listing stored platforms", err)
	}
	return platforms, nil
}

func (repositories *Repositories) MovePlatform(ctx context.Context, from, to string) ([]string, error) {
	var files []string
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		roms := tx.Model(&ROMModel{}).Select("id").Where("platform = ?", from)
		var single, discs []string
		if err := tx.Model(&ROMModel{}).Where("platform = ?", from).Pluck("rom_file_id", &single).Error; err != nil {
			return err
		}
		if err := tx.Model(&ROMDiscModel{}).Where("rom_id IN (?)", roms).Pluck("rom_file_id", &discs).Error; err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, id := range append(single, discs...) {
			if id != "" && !seen[id] {
				seen[id] = true
				files = append(files, id)
			}
		}
		return tx.Model(&ROMModel{}).Where("platform = ?", from).Update("platform", to).Error
	})
	if err != nil {
		return nil, databaseError("moving ROMs to a platform", err)
	}
	return files, nil
}

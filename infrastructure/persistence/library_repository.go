package persistence

import (
	"context"

	"github.com/lcmps/retroxide/application/rom"
	librariesdomain "github.com/lcmps/retroxide/domain/libraries"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (repositories *Repositories) SaveLibrary(ctx context.Context, library librariesdomain.Library) error {
	// A raw insert keeps created_at on its database default.
	if err := repositories.DB.WithContext(ctx).Exec(
		"INSERT INTO library (id, user_id, name) VALUES (?, ?, ?)",
		library.ID, library.UserID, library.Name,
	).Error; err != nil {
		return databaseError("saving library", err)
	}
	return nil
}

func (repositories *Repositories) ListLibrary(ctx context.Context, ownerID *string) ([]librariesdomain.Library, error) {
	query := repositories.DB.WithContext(ctx)
	if ownerID != nil {
		query = query.Where("user_id = ?", *ownerID)
	}
	var models []LibraryModel
	if err := query.Order("id ASC").Find(&models).Error; err != nil {
		return nil, databaseError("listing libraries", err)
	}
	libraries := make([]librariesdomain.Library, 0, len(models))
	for _, model := range models {
		libraries = append(libraries, libraryEntity(model))
	}
	return libraries, nil
}

func (repositories *Repositories) FindLibraryByID(ctx context.Context, libraryID string) (*librariesdomain.Library, error) {
	model, err := takeOne[LibraryModel](repositories.DB.WithContext(ctx).Where("id = ?", libraryID), "finding library")
	return mapOptional(model, err, infallible(libraryEntity))
}

func (repositories *Repositories) ListLibraryROMs(ctx context.Context, libraryID string) ([]romdomain.ROMWithFile, error) {
	query := repositories.DB.WithContext(ctx).
		Table("library_item AS i").
		Joins("JOIN rom AS r ON r.id = i.rom_id").
		Joins("JOIN rom_file AS f ON f.id = r.rom_file_id").
		Where("i.library_id = ?", libraryID).
		Order("r.id ASC")
	return scanROMsWithFiles(query, "listing library ROMs")
}

// AddLibraryItem adds romID to the library; adding an existing item is a no-op.
func (repositories *Repositories) AddLibraryItem(ctx context.Context, libraryID, romID string) error {
	item := LibraryItemModel{LibraryID: libraryID, ROMID: romID}
	if err := repositories.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&item).Error; err != nil {
		return databaseError("adding library item", err)
	}
	return nil
}

// RemoveLibraryItem reports whether the item was present.
func (repositories *Repositories) RemoveLibraryItem(ctx context.Context, libraryID, romID string) (bool, error) {
	result := repositories.DB.WithContext(ctx).Where("library_id = ? AND rom_id = ?", libraryID, romID).Delete(&LibraryItemModel{})
	if result.Error != nil {
		return false, databaseError("removing library item", result.Error)
	}
	return result.RowsAffected > 0, nil
}

func (repositories *Repositories) CountLibraryROMs(ctx context.Context, libraryIDs []string, uploaderID *string) (map[string]int, error) {
	counts := make(map[string]int, len(libraryIDs))
	if len(libraryIDs) == 0 {
		return counts, nil
	}
	query := repositories.DB.WithContext(ctx).
		Table("library_item AS i").
		Joins("JOIN rom AS r ON r.id = i.rom_id").
		Where("i.library_id IN ?", libraryIDs)
	if uploaderID != nil {
		query = query.Where("r.uploader_id = ?", *uploaderID)
	}
	var rows []struct {
		LibraryID string
		Count     int
	}
	if err := query.Select("i.library_id AS library_id, COUNT(*) AS count").Group("i.library_id").Scan(&rows).Error; err != nil {
		return nil, databaseError("counting library ROMs", err)
	}
	for _, row := range rows {
		counts[row.LibraryID] = row.Count
	}
	return counts, nil
}

func (repositories *Repositories) RenameLibrary(ctx context.Context, libraryID, name string) error {
	if err := repositories.DB.WithContext(ctx).Model(&LibraryModel{}).Where("id = ?", libraryID).Update("name", name).Error; err != nil {
		return databaseError("renaming library", err)
	}
	return nil
}

// DeleteLibrary removes the items itself rather than relying on the foreign key's cascade,
// which SQLite applies only with foreign keys turned on.
func (repositories *Repositories) DeleteLibrary(ctx context.Context, libraryID string) error {
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("library_id = ?", libraryID).Delete(&LibraryItemModel{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", libraryID).Delete(&LibraryModel{}).Error
	})
	if err != nil {
		return databaseError("deleting library", err)
	}
	return nil
}

func libraryEntity(model LibraryModel) librariesdomain.Library {
	return librariesdomain.Library{ID: model.ID, UserID: model.UserID, Name: model.Name}
}

// ShelvesWithROM lists userID's shelves (libraries) that romID is on, by name.
func (repositories *Repositories) ShelvesWithROM(ctx context.Context, userID, romID string) ([]rom.ROMShelfDTO, error) {
	var shelves []rom.ROMShelfDTO
	err := repositories.DB.WithContext(ctx).Table("library l").Select("l.id AS id, l.name AS name").
		Joins("JOIN library_item i ON i.library_id = l.id").
		Where("l.user_id = ? AND i.rom_id = ?", userID, romID).Order("l.name ASC, l.id ASC").Scan(&shelves).Error
	if err != nil {
		return nil, databaseError("listing the shelves a rom is on", err)
	}
	return shelves, nil
}

package persistence

import (
	"context"
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// discFormats are the formats of files indexed as discs.
var discFormats = []string{string(romdomain.FormatCHD), string(romdomain.FormatDVD), string(romdomain.FormatTracks)}

// ListDiscsHeldTwice finds discs stored in two files: an ISO kept as uploaded beside a CHD whose
// only track is that ISO, and disc files without an identity, indexed when another file already
// held the same disc.
func (repositories *Repositories) ListDiscsHeldTwice(ctx context.Context) ([]romdomain.HeldTwice, error) {
	db := repositories.DB.WithContext(ctx)
	var pairs [][2]string
	var isos []struct{ ISO, Disc string }
	if err := db.Table("rom_file AS f").Select("f.id AS iso, g.id AS disc").
		Joins("JOIN disc_track AS t ON t.sha1 = f.sha1 AND t.size = f.size").
		Joins("JOIN rom_file AS g ON g.id = t.rom_file_id").
		Where("f.format = ? AND g.format IN ?", string(romdomain.FormatFile), []string{string(romdomain.FormatCHD), string(romdomain.FormatDVD)}).
		Where("(SELECT COUNT(*) FROM disc_track AS u WHERE u.rom_file_id = g.id) = 1").
		Order("f.id").Scan(&isos).Error; err != nil {
		return nil, databaseError("finding ISOs held as CHDs too", err)
	}
	for _, pair := range isos {
		pairs = append(pairs, [2]string{pair.Disc, pair.ISO})
	}

	var unnamed []string
	if err := db.Model(&ROMFileModel{}).Where("disc_identity IS NULL AND format IN ?", discFormats).Order("id").Pluck("id", &unnamed).Error; err != nil {
		return nil, databaseError("finding discs without identity", err)
	}
	if len(unnamed) > 0 {
		tracks, err := repositories.FindDiscTracksByFileIDs(ctx, unnamed)
		if err != nil {
			return nil, err
		}
		first := map[string]string{}
		for _, id := range unnamed {
			if len(tracks[id]) == 0 {
				continue
			}
			identity := romdomain.DiscIdentity(tracks[id])
			holder, ok := first[identity]
			if !ok {
				if held, err := repositories.FindROMFileByDiscIdentity(ctx, identity); err != nil {
					return nil, err
				} else if held != nil {
					holder, ok = held.ID, true
				}
			}
			if ok {
				pairs = append(pairs, [2]string{holder, id})
			} else {
				first[identity] = id
			}
		}
	}
	if len(pairs) == 0 {
		return nil, nil
	}

	ids := make([]string, 0, 2*len(pairs))
	for _, pair := range pairs {
		ids = append(ids, pair[0], pair[1])
	}
	files, err := repositories.FindROMFilesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	var uses []struct{ ROMFileID, ROMID, Title string }
	if err := db.Table("rom_disc AS d").Select("d.rom_file_id, d.rom_id, r.title").Joins("JOIN rom AS r ON r.id = d.rom_id").
		Where("d.rom_file_id IN ?", ids).Order("r.title").Scan(&uses).Error; err != nil {
		return nil, databaseError("naming discs held twice", err)
	}
	var bios []string
	if err := db.Model(&BIOSModel{}).Where("rom_file_id IN ?", ids).Pluck("rom_file_id", &bios).Error; err != nil {
		return nil, databaseError("naming discs held twice", err)
	}
	held := make([]romdomain.HeldTwice, 0, len(pairs))
	for _, pair := range pairs {
		first, okFirst := files[pair[0]]
		second, okSecond := files[pair[1]]
		if !okFirst || !okSecond {
			continue
		}
		entry := romdomain.HeldTwice{Files: [2]romdomain.ROMFile{first, second}, Titles: [2][]string{{}, {}}}
		roms := [2][]string{}
		for side, id := range pair {
			for _, use := range uses {
				if use.ROMFileID == id {
					roms[side] = append(roms[side], use.ROMID)
					if !slices.Contains(entry.Titles[side], use.Title) {
						entry.Titles[side] = append(entry.Titles[side], use.Title)
					}
				}
			}
			entry.Shared = entry.Shared || slices.Contains(bios, id)
		}
		for _, romID := range roms[0] {
			entry.Shared = entry.Shared || slices.Contains(roms[1], romID)
		}
		held = append(held, entry)
	}
	return held, nil
}

// MergeDiscFiles moves everything using dropID, the same disc as keepID, onto keepID, and forgets
// dropID: its ROMs, their discs and their queued jobs. keepID takes dropID's disc identity if it
// had none. It returns the storage paths dropID held, for the caller to delete. A ROM or BIOS
// using both files, or a BIOS using dropID, is a conflict, and nothing changes.
func (repositories *Repositories) MergeDiscFiles(ctx context.Context, keepID, dropID string) ([]string, error) {
	var paths []string
	err := repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var keep, drop ROMFileModel
		if err := tx.Where("id = ?", keepID).Take(&keep).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", dropID).Take(&drop).Error; err != nil {
			return err
		}
		var both, bios int64
		if err := tx.Model(&ROMDiscModel{}).Where("rom_file_id = ? AND rom_id IN (?)", keepID,
			tx.Model(&ROMDiscModel{}).Select("rom_id").Where("rom_file_id = ?", dropID)).Count(&both).Error; err != nil {
			return err
		}
		if err := tx.Model(&BIOSModel{}).Where("rom_file_id = ?", dropID).Count(&bios).Error; err != nil {
			return err
		}
		if both > 0 || bios > 0 {
			return fault.Conflict()
		}
		for _, model := range []any{&ROMDiscModel{}, &ROMModel{}, &JobQueueModel{}, &JobDeadLetterModel{}} {
			if err := tx.Model(model).Where("rom_file_id = ?", dropID).Update("rom_file_id", keepID).Error; err != nil {
				return err
			}
		}
		var tracks []string
		if err := tx.Model(&DiscTrackModel{}).Where("rom_file_id = ? AND storage_path IS NOT NULL", dropID).Pluck("storage_path", &tracks).Error; err != nil {
			return err
		}
		if err := tx.Where("rom_file_id = ?", dropID).Delete(&DiscTrackModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("id = ?", dropID).Delete(&ROMFileModel{}).Error; err != nil {
			return err
		}
		if keep.DiscIdentity == nil && drop.DiscIdentity != nil {
			if err := tx.Model(&ROMFileModel{}).Where("id = ?", keepID).Update("disc_identity", *drop.DiscIdentity).Error; err != nil {
				return err
			}
		}
		paths = append(append([]string{drop.StoragePath}, tracks...), textOrEmpty(drop.SheetPath))
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fault.NotFound()
	}
	if _, ok := errors.AsType[*fault.Error](err); err != nil && !ok {
		return nil, databaseError("merging a disc held twice", err)
	}
	return paths, err
}

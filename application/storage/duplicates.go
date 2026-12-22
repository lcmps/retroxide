package storage

import (
	"context"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// Duplicates finds and merges discs stored twice.
type Duplicates interface {
	DuplicateDiscs(ctx context.Context) ([]discs.DuplicateDisc, error)
	MergeDuplicateDiscs(ctx context.Context) (merged int, freed uint64, err error)
}

// WithDuplicates lets administrators see and merge discs stored twice.
func (admin *Admin) WithDuplicates(duplicates Duplicates) *Admin {
	admin.duplicates = duplicates
	return admin
}

// DuplicateCopyDTO is one of the two files holding a disc.
type DuplicateCopyDTO struct {
	ROMFileID string   `json:"rom_file_id"`
	Format    string   `json:"format"`
	Size      uint64   `json:"size"`
	Titles    []string `json:"titles"`
}

// DuplicateDiscDTO is a disc stored twice: the copy a merge keeps and the one it deletes.
type DuplicateDiscDTO struct {
	Keep DuplicateCopyDTO `json:"keep"`
	Drop DuplicateCopyDTO `json:"drop"`
	// Mergeable is false when a ROM or BIOS uses both copies; such a disc is left as it is.
	Mergeable bool `json:"mergeable"`
}

// DuplicatesDTO lists the discs stored twice, and the space merging them frees.
type DuplicatesDTO struct {
	Items         []DuplicateDiscDTO `json:"items"`
	FreeableBytes uint64             `json:"freeable_bytes"`
}

// MergedDTO says what merging did.
type MergedDTO struct {
	Merged     int    `json:"merged"`
	FreedBytes uint64 `json:"freed_bytes"`
}

func (admin *Admin) Duplicates(ctx context.Context, requester identity.Requester) (DuplicatesDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return DuplicatesDTO{}, err
	}
	result := DuplicatesDTO{Items: []DuplicateDiscDTO{}}
	if admin.duplicates == nil {
		return result, nil
	}
	found, err := admin.duplicates.DuplicateDiscs(ctx)
	if err != nil {
		return DuplicatesDTO{}, err
	}
	for _, duplicate := range found {
		result.Items = append(result.Items, DuplicateDiscDTO{
			Keep: copyDTO(duplicate.Keep, duplicate.KeepTitles), Drop: copyDTO(duplicate.Drop, duplicate.DropTitles), Mergeable: duplicate.Mergeable,
		})
		if duplicate.Mergeable {
			result.FreeableBytes += duplicate.Drop.Size
		}
	}
	return result, nil
}

func copyDTO(file romdomain.ROMFile, titles []string) DuplicateCopyDTO {
	if titles == nil {
		titles = []string{}
	}
	format := string(file.Format)
	if file.Format == romdomain.FormatFile {
		format = "iso"
	} else if file.Format == romdomain.FormatDVD {
		format = string(romdomain.FormatCHD)
	}
	return DuplicateCopyDTO{ROMFileID: file.ID, Format: format, Size: file.Size, Titles: titles}
}

func (admin *Admin) MergeDuplicates(ctx context.Context, requester identity.Requester) (MergedDTO, error) {
	if err := requireAdmin(requester); err != nil {
		return MergedDTO{}, err
	}
	if admin.duplicates == nil {
		return MergedDTO{}, fault.Validation("discs stored twice cannot be merged on this server")
	}
	merged, freed, err := admin.duplicates.MergeDuplicateDiscs(ctx)
	if merged > 0 {
		admin.events.Record(ctx, audit.By(requester, auditdomain.Event{
			Action: auditdomain.ActionStorageDuplicatesMerged, TargetType: auditdomain.TargetStorage,
			Details: map[string]any{"discs": merged, "freed_bytes": freed},
		}))
	}
	return MergedDTO{Merged: merged, FreedBytes: freed}, err
}

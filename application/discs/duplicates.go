package discs

import (
	"context"
	"log/slog"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// DuplicateDisc is a disc stored twice, with the copy a merge keeps and the one it drops.
type DuplicateDisc struct {
	Keep, Drop             romdomain.ROMFile
	KeepTitles, DropTitles []string
	// Mergeable is false when a ROM or BIOS entry uses both copies.
	Mergeable bool
}

// DuplicateDiscs lists the discs the library stores twice. A merge keeps the CHD that passed its
// own check, or else the smaller copy.
func (service *Service) DuplicateDiscs(ctx context.Context) ([]DuplicateDisc, error) {
	held, err := service.repository.ListDiscsHeldTwice(ctx)
	if err != nil {
		return nil, err
	}
	duplicates := make([]DuplicateDisc, 0, len(held))
	for _, pair := range held {
		keep, drop := 0, 1
		if better(pair.Files[1], pair.Files[0]) {
			keep, drop = 1, 0
		}
		duplicates = append(duplicates, DuplicateDisc{
			Keep: pair.Files[keep], Drop: pair.Files[drop], KeepTitles: pair.Titles[keep], DropTitles: pair.Titles[drop],
			Mergeable: !pair.Shared,
		})
	}
	return duplicates, nil
}

// better reports whether candidate is the copy of a disc to keep rather than other.
func better(candidate, other romdomain.ROMFile) bool {
	if checked, otherChecked := goodCHD(candidate), goodCHD(other); checked != otherChecked {
		return checked
	}
	return candidate.Size < other.Size
}

func goodCHD(file romdomain.ROMFile) bool {
	return (file.Format == romdomain.FormatCHD || file.Format == romdomain.FormatDVD) && file.CHDCheck == romdomain.CHDCheckOK
}

// MergeDuplicateDiscs merges every disc stored twice that can be, onto the copy DuplicateDiscs
// names, and returns how many it merged and the bytes freed. The ROMs keep their titles, owners
// and libraries; only the file under them is shared. A disc being compressed is left for later.
func (service *Service) MergeDuplicateDiscs(ctx context.Context) (merged int, freed uint64, err error) {
	duplicates, err := service.DuplicateDiscs(ctx)
	if err != nil {
		return 0, 0, err
	}
	compressing, _, running := service.Compressing()
	for _, duplicate := range duplicates {
		if ctx.Err() != nil {
			return merged, freed, ctx.Err()
		}
		if !duplicate.Mergeable || running && (compressing == duplicate.Keep.ID || compressing == duplicate.Drop.ID) {
			continue
		}
		paths, err := service.repository.MergeDiscFiles(context.WithoutCancel(ctx), duplicate.Keep.ID, duplicate.Drop.ID)
		if fault.IsCode(err, fault.CodeConflict) || fault.IsCode(err, fault.CodeNotFound) {
			continue // changed since it was listed
		}
		if err != nil {
			return merged, freed, err
		}
		slog.InfoContext(ctx, "merged a disc stored twice", "kept", duplicate.Keep.ID, "dropped", duplicate.Drop.ID)
		service.release(ctx, paths...)
		service.discChanged(ctx, duplicate.Keep.ID)
		merged++
		freed += duplicate.Drop.Size
	}
	return merged, freed, nil
}

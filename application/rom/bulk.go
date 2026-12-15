package rom

import (
	"context"
	"fmt"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
)

// MaxBulkROMs is the most ROMs one bulk request may cover, after its selection is resolved.
const MaxBulkROMs = 5000

// Selection names the ROMs a bulk action applies to: either ROMIDs, or every ROM the library's
// Filter matches. Exclude removes ROMs from either.
type Selection struct {
	ROMIDs  []string
	Filter  *SelectionFilter
	Exclude []string
}

// SelectionFilter is the part of the library's listing a selection can match on.
type SelectionFilter struct {
	Search   *string
	Platform *string
}

// SelectionRepository finds the ROMs a filter selects.
type SelectionRepository interface {
	// ListROMIDs returns up to limit IDs of ROMs matching filter, by title and then ID.
	ListROMIDs(ctx context.Context, filter ROMFilter, limit int) ([]string, error)
}

// BulkService applies one action to many ROMs, each through the same path as the action on a
// single ROM, so access checks, audit events and clean-up are the same.
type BulkService struct {
	roms       *Service
	selections SelectionRepository
}

func NewBulkService(roms *Service, selections SelectionRepository) *BulkService {
	return &BulkService{roms: roms, selections: selections}
}

// Resolve returns the IDs of the ROMs selection names, in order, without duplicates or excluded
// ROMs. A filter matches only what the requester's library listing would show; IDs are returned
// as given, and each action checks access to them one by one.
func (service *BulkService) Resolve(ctx context.Context, requester identity.Requester, selection Selection) ([]string, error) {
	if (selection.Filter == nil) == (len(selection.ROMIDs) == 0) {
		return nil, fault.Validation("select either ROM IDs or a filter")
	}
	excluded := make(map[string]bool, len(selection.Exclude))
	for _, id := range selection.Exclude {
		excluded[id] = true
	}
	candidates := selection.ROMIDs
	if selection.Filter != nil {
		if search := selection.Filter.Search; search != nil && len([]rune(*search)) > maxSearchLength {
			return nil, fault.Validation("search must be at most 100 characters")
		}
		filter := ROMFilter{Search: selection.Filter.Search, Platform: selection.Filter.Platform}
		if !requester.HasBroadAccess() {
			filter.UploaderID = &requester.UserID
		}
		// Excluded ROMs are read too, so the limit is checked on what remains once they are removed.
		ids, err := service.selections.ListROMIDs(ctx, filter, MaxBulkROMs+len(excluded)+1)
		if err != nil {
			return nil, err
		}
		candidates = ids
	}
	seen := make(map[string]bool, len(candidates))
	resolved := make([]string, 0, min(len(candidates), MaxBulkROMs))
	for _, id := range candidates {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || excluded[id] {
			continue
		}
		seen[id] = true
		if len(resolved) == MaxBulkROMs {
			return nil, fault.TooMany(fmt.Sprintf("select at most %d ROMs at a time", MaxBulkROMs))
		}
		resolved = append(resolved, id)
	}
	if len(resolved) == 0 {
		return nil, fault.Validation("the selection matches no ROMs")
	}
	return resolved, nil
}

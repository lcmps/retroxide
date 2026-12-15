package rom

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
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
	libraries  Libraries
	rescrapes  RescrapeQueue
	wake       func()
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

// Codes a bulk action gives for the ROMs it skipped.
const (
	SkipNotFound         = "not_found"
	SkipNotCompressible  = "not_compressible"
	SkipAlreadyRequested = "already_requested"
	SkipNotInLibrary     = "not_in_library"
	// SkipFailed is any other error; it is logged, and the response does not say what it was.
	SkipFailed = "failed"
)

// BulkResultDTO reports how many ROMs an action was done for, and which it skipped and why.
type BulkResultDTO struct {
	Done    int          `json:"done"`
	Skipped []SkippedDTO `json:"skipped"`
}

type SkippedDTO struct {
	ID   string `json:"id"`
	Code string `json:"code"`
}

// RescrapeQueue queues fetching a ROM's metadata again in the background.
type RescrapeQueue interface {
	// EnqueueRescrape reports false when the ROM already has one queued.
	EnqueueRescrape(ctx context.Context, romID, romFileID string) (bool, error)
}

// WithRescrapes lets bulk actions fetch metadata again, queueing it and calling wake once a
// request has queued any.
func (service *BulkService) WithRescrapes(queue RescrapeQueue, wake func()) *BulkService {
	service.rescrapes, service.wake = queue, wake
	return service
}

// Rescrape queues fetching metadata again for each selected ROM. Like the single-ROM fetch, it
// fills in only what is missing.
func (service *BulkService) Rescrape(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error) {
	if service.rescrapes == nil || service.roms.scraper == nil {
		return BulkResultDTO{}, fault.Validation("this server does not fetch metadata")
	}
	result, err := service.each(ctx, requester, "rescrape", selection, func(romID string) (string, error) {
		rom, err := service.roms.findAccessibleROM(ctx, requester, romID)
		if err != nil {
			return "", err
		}
		queued, err := service.rescrapes.EnqueueRescrape(ctx, rom.ID, rom.ROMFileID)
		if err != nil {
			return "", err
		}
		if !queued {
			return SkipAlreadyRequested, nil
		}
		service.roms.record(ctx, requester, auditdomain.ActionROMRescrapeRequested, rom.ID, rom.Identity.Title, nil)
		return "", nil
	})
	if result.Done > 0 && service.wake != nil {
		service.wake()
	}
	return result, err
}

// Libraries changes which ROMs a library holds.
type Libraries interface {
	Accessible(ctx context.Context, requester identity.Requester, libraryID string) error
	AddItem(ctx context.Context, requester identity.Requester, libraryID, romID string) error
	RemoveItem(ctx context.Context, requester identity.Requester, libraryID, romID string) error
}

// WithLibraries lets bulk actions add ROMs to libraries and remove them.
func (service *BulkService) WithLibraries(libraries Libraries) *BulkService {
	service.libraries = libraries
	return service
}

// each resolves selection and runs act for every ROM it names, carrying on past ROMs act fails
// for. act returns the code of a ROM it skipped, or an error; not found is a skip. It stops only
// when ctx ends, keeping what was done.
func (service *BulkService) each(ctx context.Context, requester identity.Requester, action string, selection Selection, act func(romID string) (string, error)) (BulkResultDTO, error) {
	ids, err := service.Resolve(ctx, requester, selection)
	if err != nil {
		return BulkResultDTO{}, err
	}
	result := BulkResultDTO{Skipped: []SkippedDTO{}}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		code, err := act(id)
		switch {
		case err == nil && code == "":
			result.Done++
			continue
		case err == nil:
		case fault.IsCode(err, fault.CodeNotFound):
			code = SkipNotFound
		default:
			code = SkipFailed
			slog.WarnContext(ctx, "bulk action failed for a ROM", "action", action, "rom_id", id, "error", err)
		}
		result.Skipped = append(result.Skipped, SkippedDTO{ID: id, Code: code})
	}
	return result, nil
}

// Delete deletes every selected ROM, each in its own transaction.
func (service *BulkService) Delete(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error) {
	return service.each(ctx, requester, "delete", selection, func(romID string) (string, error) {
		return "", service.roms.Delete(ctx, requester, romID)
	})
}

// Compress asks for every disc of the selected ROMs that can be compressed and is not already
// waiting to be compressed, then wakes the compressor once.
func (service *BulkService) Compress(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error) {
	if service.roms.discs == nil {
		return BulkResultDTO{}, fault.Validation("this server cannot compress discs")
	}
	result, err := service.each(ctx, requester, "compress", selection, func(romID string) (string, error) {
		rom, subjects, err := service.roms.downloadSubjects(ctx, requester, romID)
		if err != nil {
			return "", err
		}
		var requested []discSubject
		waiting := false
		for _, subject := range subjects {
			switch {
			case !service.roms.discs.CanCompressFile(ctx, subject.file):
			case subject.file.CompressRequested:
				waiting = true
			default:
				requested = append(requested, subject)
			}
		}
		if len(requested) == 0 {
			if waiting {
				return SkipAlreadyRequested, nil
			}
			return SkipNotCompressible, nil
		}
		return "", service.roms.requestCompressionOf(ctx, requester, *rom, requested)
	})
	if result.Done > 0 {
		service.roms.wakeCompressorIfSet()
	}
	return result, err
}

// AddToLibrary adds the selected ROMs to a library the requester may change; ROMs already in it
// count as added.
func (service *BulkService) AddToLibrary(ctx context.Context, requester identity.Requester, libraryID string, selection Selection) (BulkResultDTO, error) {
	if err := service.library(ctx, requester, libraryID); err != nil {
		return BulkResultDTO{}, err
	}
	return service.each(ctx, requester, "library_add", selection, func(romID string) (string, error) {
		return "", service.libraries.AddItem(ctx, requester, libraryID, romID)
	})
}

// RemoveFromLibrary takes the selected ROMs out of a library the requester may change.
func (service *BulkService) RemoveFromLibrary(ctx context.Context, requester identity.Requester, libraryID string, selection Selection) (BulkResultDTO, error) {
	if err := service.library(ctx, requester, libraryID); err != nil {
		return BulkResultDTO{}, err
	}
	return service.each(ctx, requester, "library_remove", selection, func(romID string) (string, error) {
		// The library was checked, so not found means the ROM was not in it.
		err := service.libraries.RemoveItem(ctx, requester, libraryID, romID)
		if fault.IsCode(err, fault.CodeNotFound) {
			return SkipNotInLibrary, nil
		}
		return "", err
	})
}

// library checks, once for the whole request, that the requester may change libraryID.
func (service *BulkService) library(ctx context.Context, requester identity.Requester, libraryID string) error {
	if service.libraries == nil {
		return fault.Internal(errors.New("libraries are not configured"))
	}
	if strings.TrimSpace(libraryID) == "" {
		return fault.Validation("choose a library")
	}
	return service.libraries.Accessible(ctx, requester, libraryID)
}

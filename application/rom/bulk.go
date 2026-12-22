package rom

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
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
	// Library keeps the ROMs in this library, as the library's listing does.
	Library *string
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

// BulkAPI is what the HTTP layer needs of BulkService.
type BulkAPI interface {
	Preview(ctx context.Context, requester identity.Requester, selection Selection) (BulkPreviewDTO, error)
	Delete(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error)
	Compress(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error)
	Rescrape(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error)
	ApplyDATNames(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error)
	AddToLibrary(ctx context.Context, requester identity.Requester, libraryID string, selection Selection) (BulkResultDTO, error)
	RemoveFromLibrary(ctx context.Context, requester identity.Requester, libraryID string, selection Selection) (BulkResultDTO, error)
	Download(ctx context.Context, requester identity.Requester, selection Selection) (DownloadOutput, error)
}

var _ BulkAPI = (*BulkService)(nil)

func NewBulkService(roms *Service, selections SelectionRepository) *BulkService {
	return &BulkService{roms: roms, selections: selections}
}

// Resolve returns the IDs of the ROMs selection names, in order, without duplicates or excluded
// ROMs. A filter matches only what the requester's library listing would show; IDs are returned
// as given, and each action checks access to them one by one.
func (service *BulkService) Resolve(ctx context.Context, requester identity.Requester, selection Selection) ([]string, error) {
	// Client tokens can read every ROM, which must not extend to changing many at once.
	if requester.Role == identity.RoleClient || requester.UserID == "" {
		return nil, fault.Forbidden()
	}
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
		filter := ROMFilter{Search: selection.Filter.Search, Platform: selection.Filter.Platform, Library: selection.Filter.Library}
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
	// SkipNotVerified is a ROM with no disc verified against its DAT, so no DAT name to apply.
	SkipNotVerified = "not_verified"
	// SkipAlreadyNamed is a ROM that already carries its DAT game's name.
	SkipAlreadyNamed = "already_named"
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
	Code string `json:"code" ts:"BulkSkipCode"`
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

// ApplyDATNames names each selected ROM after the DAT game it was verified as, as the ROM page's
// "Use the DAT name" does, but saved at once.
func (service *BulkService) ApplyDATNames(ctx context.Context, requester identity.Requester, selection Selection) (BulkResultDTO, error) {
	if service.roms.verifications == nil {
		return BulkResultDTO{}, fault.Validation("this server does not check ROMs against DATs")
	}
	return service.each(ctx, requester, "dat_name", selection, func(romID string) (string, error) {
		return service.roms.ApplyDATName(ctx, requester, romID)
	})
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

// BulkPreviewDTO describes what a selection covers, for confirming an action on it.
type BulkPreviewDTO struct {
	ROMs  int `json:"roms"`
	Discs int `json:"discs"`
	// Bytes is the size the ROMs are stored at; a download can differ, as discs kept as tracks
	// are rebuilt and the zip compresses what it can.
	Bytes uint64 `json:"bytes"`
	// Compressible counts the discs that can be compressed and are not already waiting to be.
	Compressible int `json:"compressible"`
	// DATNames counts the ROMs applying DAT names would change.
	DATNames int `json:"dat_names"`
	// Skipped counts selected ROMs the requester cannot see, or that are gone.
	Skipped int `json:"skipped"`
}

// Preview reports how many ROMs and discs selection covers, and their size.
func (service *BulkService) Preview(ctx context.Context, requester identity.Requester, selection Selection) (BulkPreviewDTO, error) {
	ids, err := service.Resolve(ctx, requester, selection)
	if err != nil {
		return BulkPreviewDTO{}, err
	}
	var preview BulkPreviewDTO
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return BulkPreviewDTO{}, err
		}
		rom, subjects, err := service.roms.downloadSubjects(ctx, requester, id)
		if fault.IsCode(err, fault.CodeNotFound) {
			preview.Skipped++
			continue
		}
		if err != nil {
			return BulkPreviewDTO{}, err
		}
		preview.ROMs++
		if _, code, err := service.roms.datNamed(ctx, *rom, subjects); err != nil {
			return BulkPreviewDTO{}, err
		} else if code == "" {
			preview.DATNames++
		}
		preview.Discs += len(subjects)
		for _, subject := range subjects {
			preview.Bytes += subject.file.Size
			if service.roms.discs != nil && !subject.file.CompressRequested && service.roms.discs.CanCompressFile(ctx, subject.file) {
				preview.Compressible++
			}
		}
	}
	return preview, nil
}

// Download zips every selected ROM the requester can see, one folder per platform, in the format
// each would download in on its own (every disc, for a title of several). ROMs are looked up as
// the zip is written, so it starts at once however many there are; those left out are listed in
// SKIPPED.txt at its root.
func (service *BulkService) Download(ctx context.Context, requester identity.Requester, selection Selection) (DownloadOutput, error) {
	if service.roms.discs == nil {
		return DownloadOutput{}, fault.Validation("this server cannot build zips")
	}
	ids, err := service.Resolve(ctx, requester, selection)
	if err != nil {
		return DownloadOutput{}, err
	}
	type included struct {
		romID string
		file  romdomain.ROMFile
	}
	var written []included
	var skipped strings.Builder
	titles := func(yield func(romdomain.ArchiveTitle, error) bool) {
		for _, id := range ids {
			rom, subjects, err := service.roms.downloadSubjects(ctx, requester, id)
			if err != nil {
				reason := "not found"
				if !fault.IsCode(err, fault.CodeNotFound) {
					reason = "could not be read"
					slog.WarnContext(ctx, "left a ROM out of a zip", "rom_id", id, "error", err)
				}
				fmt.Fprintf(&skipped, "%s\t%s\n", id, reason)
				continue
			}
			primary := primaryDisc(*rom, subjects)
			title := romdomain.ArchiveTitle{
				Folder: sanitizeFilename(romdomain.PlatformName(rom.Identity.Platform)),
				Name:   downloadTitle(*rom, optionalFilename(primary.disc)),
				Discs:  make([]romdomain.ArchiveDisc, len(subjects)),
			}
			for index, subject := range subjects {
				title.Discs[index] = romdomain.ArchiveDisc{
					ROMFile: subject.file, Name: strings.TrimSuffix(subject.filename, path.Ext(subject.filename)),
					Filename: subject.filename, AsTracks: subject.options[0].Format == DownloadTracks,
				}
			}
			written = append(written, included{rom.ID, primary.file})
			if !yield(title, nil) {
				return
			}
		}
	}
	note := func() (string, string) {
		if skipped.Len() == 0 {
			return "", ""
		}
		return "SKIPPED.txt", "These ROMs were selected but are not in this zip:\n\n" + skipped.String()
	}
	return DownloadOutput{
		Filename: "retroxide-" + time.Now().UTC().Format("2006-01-02") + ".zip", MIMEType: "application/zip",
		Archive: func(out io.Writer) error {
			return service.roms.discs.ArchiveTitles(context.WithoutCancel(ctx), titles, note, out)
		},
		// Each ROM in the zip is a download of it, as if downloaded on its own.
		Served: func(ctx context.Context, _ int64) {
			if service.roms.audit == nil {
				return
			}
			for _, rom := range written {
				service.roms.audit.DownloadServed(ctx, rom.romID, rom.file.ID, rom.file.Hash.SHA256, rom.file.Size)
			}
		},
	}, nil
}

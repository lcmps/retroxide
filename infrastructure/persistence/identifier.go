package persistence

import (
	"context"
	"errors"
	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"path"
	"strings"

	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/jobs"
	"github.com/lcmps/retroxide/application/uploads"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	uploadsdomain "github.com/lcmps/retroxide/domain/uploads"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Identifier struct {
	database *gorm.DB
	discs    DiscIndexer
	known    uploads.KnownList
	events   audit.Recorder
	// afterIdentify runs once an upload became a ROM, before that is recorded.
	afterIdentify func(ctx context.Context, uploadID, romFileID string)
}

// AfterIdentify runs check once an upload has become a ROM and that is committed, before the
// identification is recorded, so the record names the ROM as check left it.
func (identifier *Identifier) AfterIdentify(check func(ctx context.Context, uploadID, romFileID string)) *Identifier {
	identifier.afterIdentify = check
	return identifier
}

// WithAudit records BIOS files that identification adds with recorder.
func (identifier *Identifier) WithAudit(recorder audit.Recorder) *Identifier {
	identifier.events = recorder
	return identifier
}

// DiscIndexer recognizes disc images among uploaded files.
type DiscIndexer interface {
	// Index records a CHD's tracks; a disc the library already has is ROMAlreadyExists.
	Index(ctx context.Context, romFile romdomain.ROMFile, base string) error
}

// The job pipeline falls back to the filename only through an identifier that can.
var _ jobs.FilenameCompleter = (*Identifier)(nil)

func NewIdentifier(database *gorm.DB) *Identifier {
	return &Identifier{database: database}
}

// WithDiscs makes identification index disc images first, refusing discs already in the library.
func (identifier *Identifier) WithDiscs(discs DiscIndexer) *Identifier {
	identifier.discs = discs
	return identifier
}

// WithBIOS makes identification turn BIOS files (recognized by known, or uploaded as BIOS files)
// into BIOS entries, which are never indexed as discs.
func (identifier *Identifier) WithBIOS(known uploads.KnownList) *Identifier {
	identifier.known = known
	return identifier
}

func (identifier *Identifier) Identify(ctx context.Context, uploadID, romFileID string) error {
	isBIOS, err := identifier.isBIOS(ctx, uploadID, romFileID)
	if err != nil {
		return err
	}
	if identifier.discs != nil && !isBIOS {
		// Indexing reads the whole image, so it runs before, not inside, the transaction below:
		// holding its locks for minutes would stall every other write.
		duplicate, kept, err := identifier.indexDisc(ctx, uploadID, romFileID)
		if err != nil {
			return err
		}
		if duplicate {
			return identifier.refuseDuplicateDisc(ctx, uploadID, romFileID, kept)
		}
	}
	return identifier.inTransaction(ctx, uploadID, romFileID, func(service *uploads.IdentifyService) error {
		return service.Identify(ctx, uploadID, romFileID)
	})
}

// CompleteWithFilename records the upload as a ROM named after its file, once identification has
// failed for good. It skips indexing, which may be what keeps failing, so the file is kept as
// a plain file.
func (identifier *Identifier) CompleteWithFilename(ctx context.Context, uploadID, romFileID string) error {
	err := identifier.inTransaction(ctx, uploadID, romFileID, func(service *uploads.IdentifyService) error {
		return service.CompleteWithFilename(ctx, uploadID, romFileID)
	})
	if err != nil {
		// This was the last attempt, and the failed transaction rolled back the failed status it
		// recorded, so it is recorded on its own: the upload must not stay "processing" forever.
		if markErr := identifier.markFailed(context.WithoutCancel(ctx), uploadID, err); markErr != nil {
			return errors.Join(err, markErr)
		}
	}
	return err
}

// markFailed ends an upload still being processed as failed, with err as its reason.
func (identifier *Identifier) markFailed(ctx context.Context, uploadID string, cause error) error {
	return identifier.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repositories := NewRepositories(tx)
		upload, err := repositories.FindUpload(ctx, uploadID)
		if err != nil || upload == nil || upload.Status != uploadsdomain.UploadStatusProcessing {
			return err
		}
		if err := upload.TransitionTo(uploadsdomain.UploadStatusFailed); err != nil {
			return fault.Internal(err)
		}
		message := cause.Error()
		upload.ErrorMessage = &message
		return repositories.SaveUpload(ctx, *upload)
	})
}

// inTransaction locks the ROM file and the upload, then runs identify on an upload still being
// processed; one already identified, or failed for good, is left alone.
func (identifier *Identifier) inTransaction(ctx context.Context, uploadID, romFileID string, identify func(*uploads.IdentifyService) error) error {
	var service *uploads.IdentifyService
	err := identifier.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var file ROMFileModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", romFileID).Take(&file).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound()
			}
			return err
		}
		var upload UploadModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", uploadID).Take(&upload).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fault.NotFound()
			}
			return err
		}
		if upload.Status != string(uploadsdomain.UploadStatusProcessing) {
			return nil
		}
		repositories := NewRepositories(tx)
		service = uploads.NewIdentifyService(repositories, repositories)
		if identifier.known != nil {
			service.WithBIOS(repositories, identifier.known)
		}
		return identify(service)
	})
	if err != nil {
		if _, ok := errors.AsType[*fault.Error](err); ok {
			return err
		}
		return databaseError("identifying ROM transactionally", err)
	}
	// Recorded once committed: SQLite has one writer, and the transaction holds it until then.
	if service == nil {
		return nil
	}
	created := service.CreatedBIOS()
	if created == nil && identifier.afterIdentify != nil {
		identifier.afterIdentify(ctx, uploadID, romFileID)
	}
	if identifier.events == nil {
		return nil
	}
	if created != nil {
		identifier.events.Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorUser, ActorID: created.UploaderID,
			Action: auditdomain.ActionBIOSUploaded, TargetType: auditdomain.TargetBIOS, TargetID: created.ID, TargetName: created.Filename,
			Details: map[string]any{"platform": created.Platform, "recognized": created.Recognized},
		})
		return nil
	}
	identifier.recordIdentified(ctx, uploadID)
	return nil
}

// recordIdentified records the ROM an upload became, once that is committed. Failing to read it
// back only loses the event: the identification itself succeeded.
func (identifier *Identifier) recordIdentified(ctx context.Context, uploadID string) {
	repositories := NewRepositories(identifier.database)
	upload, err := repositories.FindUpload(ctx, uploadID)
	if err != nil || upload == nil || upload.ROMID == nil {
		return
	}
	rom, err := repositories.FindROMByID(ctx, *upload.ROMID)
	if err != nil || rom == nil {
		return
	}
	identifier.events.Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorSystem,
		Action:    auditdomain.ActionUploadIdentified, TargetType: auditdomain.TargetROM, TargetID: rom.ID, TargetName: rom.Identity.Title,
		Details: map[string]any{
			"upload_id": uploadID, "filename": upload.OriginalFilename, "platform": rom.Identity.Platform,
			"identified_by": rom.Identity.IdentifiedBy, "confidence": rom.Identity.Confidence, "uploader_id": upload.UploaderID,
		},
	})
}

// indexDisc indexes the uploaded file if it may be a disc image, reporting a disc the library
// already holds in another file, and whether this upload's CHD now holds it in place of a larger
// copy.
func (identifier *Identifier) indexDisc(ctx context.Context, uploadID, romFileID string) (duplicate, kept bool, err error) {
	repositories := NewRepositories(identifier.database)
	romFile, err := repositories.FindROMFileByID(ctx, romFileID)
	if err != nil || romFile == nil {
		return false, false, err
	}
	upload, err := repositories.FindUpload(ctx, uploadID)
	if err != nil || upload == nil || upload.Status != uploadsdomain.UploadStatusProcessing {
		return false, false, err
	}
	base := strings.TrimSuffix(upload.OriginalFilename, path.Ext(upload.OriginalFilename))
	err = identifier.discs.Index(ctx, *romFile, base)
	if fault.IsCode(err, fault.CodeROMAlreadyExists) {
		return true, errors.Is(err, discs.ErrKeptAsUpload), nil
	}
	return false, false, err
}

// refuseDuplicateDisc fails an upload whose disc the library already has, and forgets its file;
// kept says the upload's CHD now holds that disc, in place of the larger copy.
func (identifier *Identifier) refuseDuplicateDisc(ctx context.Context, uploadID, romFileID string, kept bool) error {
	err := identifier.database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repositories := NewRepositories(tx)
		upload, err := repositories.FindUpload(ctx, uploadID)
		if err != nil || upload == nil || upload.Status != uploadsdomain.UploadStatusProcessing {
			return err
		}
		if err := upload.TransitionTo(uploadsdomain.UploadStatusFailed); err != nil {
			return fault.Internal(err)
		}
		message := "This disc is already in the library."
		if kept {
			message = "This disc was already in the library. It is now stored as this CHD, which is smaller."
		}
		upload.ErrorMessage = &message
		if err := repositories.SaveUpload(ctx, *upload); err != nil {
			return err
		}
		return repositories.DeleteUnusedROMFile(ctx, romFileID)
	})
	if err != nil {
		if _, ok := errors.AsType[*fault.Error](err); ok {
			return err
		}
		return databaseError("refusing a duplicate disc", err)
	}
	return nil
}

// isBIOS reports whether the upload becomes a BIOS entry, before anything reads the whole file.
func (identifier *Identifier) isBIOS(ctx context.Context, uploadID, romFileID string) (bool, error) {
	if identifier.known == nil {
		return false, nil
	}
	repositories := NewRepositories(identifier.database)
	upload, err := repositories.FindUpload(ctx, uploadID)
	if err != nil || upload == nil {
		return false, err
	}
	romFile, err := repositories.FindROMFileByID(ctx, romFileID)
	if err != nil || romFile == nil {
		return false, err
	}
	_, _, isBIOS := uploads.IsBIOSUpload(*upload, *romFile, identifier.known)
	return isBIOS, nil
}

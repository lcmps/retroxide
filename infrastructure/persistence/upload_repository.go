package persistence

import (
	"context"
	"database/sql"

	"github.com/lcmps/retroxide/application/fault"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	uploadsdomain "github.com/lcmps/retroxide/domain/uploads"
	"gorm.io/gorm"
)

// SaveUpload inserts a processing upload, or updates an existing one once it reaches a final state.
func (repositories *Repositories) SaveUpload(ctx context.Context, upload uploadsdomain.Upload) error {
	model := uploadModel(upload)
	if upload.Status == uploadsdomain.UploadStatusProcessing {
		if err := repositories.DB.WithContext(ctx).Save(&model).Error; err != nil {
			return databaseError("saving upload", err)
		}
		return nil
	}
	result := repositories.DB.WithContext(ctx).Model(&UploadModel{}).Where("id = ?", upload.ID).Select("*").Updates(&model)
	if result.Error != nil {
		return databaseError("updating upload", result.Error)
	}
	if result.RowsAffected == 0 {
		return fault.NotFound()
	}
	return nil
}

// SaveUploadWithJob records a new upload and queues its first job in one transaction, so there is
// never an upload without its job or a job for a missing upload.
func (repositories *Repositories) SaveUploadWithJob(ctx context.Context, upload uploadsdomain.Upload, job jobsdomain.Payload) error {
	return repositories.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := NewRepositories(tx).SaveUpload(ctx, upload); err != nil {
			return err
		}
		return enqueue(tx, job)
	})
}

func (repositories *Repositories) FindUpload(ctx context.Context, uploadID string) (*uploadsdomain.Upload, error) {
	model, err := takeOne[UploadModel](repositories.DB.WithContext(ctx).Where("id = ?", uploadID), "finding upload")
	return mapOptional(model, err, infallible(uploadEntity))
}

func uploadModel(upload uploadsdomain.Upload) UploadModel {
	return UploadModel{
		ID: upload.ID, UploaderID: upload.UploaderID, OriginalFilename: upload.OriginalFilename,
		Status: string(upload.Status), ErrorMessage: upload.ErrorMessage, ROMID: upload.ROMID,
		BIOS: upload.BIOS, BIOSPlatform: upload.BIOSPlatform, BIOSID: upload.BIOSID,
	}
}

func uploadEntity(model UploadModel) uploadsdomain.Upload {
	return uploadsdomain.Upload{
		ID: model.ID, UploaderID: model.UploaderID, OriginalFilename: model.OriginalFilename,
		Status: uploadsdomain.UploadStatus(model.Status), ErrorMessage: model.ErrorMessage, ROMID: model.ROMID,
		BIOS: model.BIOS, BIOSPlatform: model.BIOSPlatform, BIOSID: model.BIOSID,
	}
}

func (repositories *Repositories) FindROMIDByUploadID(ctx context.Context, uploadID string) (*string, error) {
	// NullString, as an upload that became no ROM, such as a disc already in the library, has
	// none: the drivers cannot read NULL into a *string here.
	var romIDs []sql.NullString
	if err := repositories.DB.WithContext(ctx).Model(&UploadModel{}).
		Where("id = ?", uploadID).Limit(1).Pluck("rom_id", &romIDs).Error; err != nil {
		return nil, databaseError("finding the rom of an upload", err)
	}
	if len(romIDs) == 0 || !romIDs[0].Valid {
		return nil, nil
	}
	return &romIDs[0].String, nil
}

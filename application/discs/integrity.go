package discs

import (
	"context"
	"io"
	"log/slog"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// CheckCHD checks a stored CHD against the hashes stored in it, unless it was checked before. It
// reads the whole file. A file that is no CHD is left alone.
func (service *Service) CheckCHD(ctx context.Context, romFileID string) error {
	romFile, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil || romFile == nil || romFile.CHDCheck != "" || romFile.Format == romdomain.FormatTracks {
		return err
	}
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return err
	}
	return service.checkCHD(ctx, *romFile, random, content.Size)
}

// checkCHD records how the CHD in content compares with the hashes stored in it. A damaged one is
// only reported: it can still be downloaded, and may be the only copy there is.
func (service *Service) checkCHD(ctx context.Context, romFile romdomain.ROMFile, content io.ReaderAt, size int64) error {
	check, err := service.images.Check(ctx, content, size)
	if err != nil {
		return err
	}
	return service.recordCHDCheck(ctx, romFile, check)
}

// recordCHDCheck records check, unless it is no news.
func (service *Service) recordCHDCheck(ctx context.Context, romFile romdomain.ROMFile, check romdomain.CHDCheck) error {
	if check == "" || check == romFile.CHDCheck {
		return nil
	}
	if check == romdomain.CHDCheckMismatch || check == romdomain.CHDCheckDamaged {
		slog.WarnContext(ctx, "a CHD failed its own check", "rom_file_id", romFile.ID, "check", string(check))
	}
	return service.repository.SetCHDCheck(ctx, romFile.ID, check)
}

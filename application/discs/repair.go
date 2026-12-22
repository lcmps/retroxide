package discs

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// RepairCHD corrects the hashes stored in a CHD whose content does not match them. Every block of
// such a CHD passes its own checksum, or it would count as damaged, so the stored hashes are
// what is most likely wrong. The content is not changed: what a disc lost before it was
// compressed stays lost.
//
// The corrected CHD replaces the stored one once it was read back whole. A CHD that needs no
// repair, or no longer exists, is left alone.
func (service *Service) RepairCHD(ctx context.Context, romFileID string) error {
	romFile, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil || romFile == nil || romFile.CHDCheck != romdomain.CHDCheckMismatch && romFile.CHDCheck != romdomain.CHDCheckRepairing {
		return err
	}
	if err := service.repository.SetCHDCheck(ctx, romFileID, romdomain.CHDCheckRepairing); err != nil {
		return err
	}
	err = service.repairCHD(ctx, *romFile)
	if err != nil {
		// The repair can be asked for again, also when the server is stopping.
		if resetErr := service.repository.SetCHDCheck(context.WithoutCancel(ctx), romFileID, romdomain.CHDCheckMismatch); resetErr != nil {
			slog.WarnContext(ctx, "could not record that a CHD was not repaired", "rom_file_id", romFileID, "error", resetErr)
		}
		return err
	}
	service.discChanged(ctx, romFileID)
	return nil
}

func (service *Service) repairCHD(ctx context.Context, romFile romdomain.ROMFile) error {
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return err
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return err
	}
	work, err := service.storage.WorkDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	output := filepath.Join(work, "disc.chd")
	repaired, err := os.Create(output)
	if err != nil {
		return err
	}
	defer repaired.Close()
	if err := service.images.WriteRepaired(ctx, random, content.Size, repaired); err != nil {
		return err
	}
	if err := repaired.Sync(); err != nil {
		return err
	}
	info, err := repaired.Stat()
	if err != nil {
		return err
	}
	if check, err := service.images.Check(ctx, repaired, info.Size()); err != nil {
		return err
	} else if check != romdomain.CHDCheckOK || info.Size() != content.Size {
		return errors.New("discs: the repaired CHD still fails its own check; keeping the stored one")
	}
	hash, key, err := service.adoptCHD(ctx, output, repaired, info.Size())
	if err != nil {
		return err
	}
	if err := service.repository.ReplaceROMFileContent(context.WithoutCancel(ctx), romFile.ID, hash, uint64(info.Size()), key, romFile.Format); err != nil {
		return err
	}
	service.release(ctx, romFile.StoragePath)
	return nil
}

package rom

import (
	"context"
	"log/slog"

	"github.com/lcmps/retroxide/application/fault"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// WithCHDRepair sets how the repair of a CHD is queued. It reads the whole file twice, so it runs
// as a job.
func (service *Service) WithCHDRepair(queue func(ctx context.Context, romFileID string) error) *Service {
	service.queueCHDRepair = queue
	return service
}

func (service *Service) RequestCHDRepair(ctx context.Context, requester identity.Requester, romID string, disc int) (ROMDetailDTO, error) {
	rom, subjects, err := service.downloadSubjects(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	var subject *discSubject
	for index := range subjects {
		if subjects[index].disc.Number == disc || disc == 0 && len(subjects) == 1 {
			subject = &subjects[index]
		}
	}
	switch {
	case subject == nil && disc == 0:
		return ROMDetailDTO{}, fault.Validation("disc is required for a title of several discs")
	case subject == nil:
		return ROMDetailDTO{}, fault.NotFound()
	case subject.file.CHDCheck == romdomain.CHDCheckRepairing:
		return service.detailFrom(ctx, requester, *rom, subjects) // asked for already
	case subject.file.CHDCheck != romdomain.CHDCheckMismatch || service.queueCHDRepair == nil:
		return ROMDetailDTO{}, fault.Validation("only a CHD that does not match the hash stored in it can be repaired")
	}
	if err := service.repository.SetCHDCheck(ctx, subject.file.ID, romdomain.CHDCheckRepairing); err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.queueCHDRepair(ctx, subject.file.ID); err != nil {
		if resetErr := service.repository.SetCHDCheck(context.WithoutCancel(ctx), subject.file.ID, romdomain.CHDCheckMismatch); resetErr != nil {
			slog.WarnContext(ctx, "could not undo a CHD repair request", "rom_file_id", subject.file.ID, "error", resetErr)
		}
		return ROMDetailDTO{}, err
	}
	subject.file.CHDCheck = romdomain.CHDCheckRepairing
	service.record(ctx, requester, auditdomain.ActionROMRepairRequested, rom.ID, rom.Identity.Title, map[string]any{"disc": subject.disc.Number})
	return service.detailFrom(ctx, requester, *rom, subjects)
}

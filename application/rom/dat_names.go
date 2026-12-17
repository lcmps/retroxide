package rom

import (
	"context"
	"strings"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// datNamedConfidence is a ROM's confidence once named after its DAT game, the same as a
// metadata match's.
const datNamedConfidence = 95

// ApplyDATName names a ROM after the DAT game its first verified disc matched: the game's name
// without its tags as the title, and, when the ROM has none, the DAT's regions and revision.
// A region or version someone set is kept. It returns "" when it changed the ROM, or the code of
// why it did not: SkipNotVerified or SkipAlreadyNamed.
func (service *Service) ApplyDATName(ctx context.Context, requester identity.Requester, romID string) (string, error) {
	rom, subjects, err := service.downloadSubjects(ctx, requester, romID)
	if err != nil {
		return "", err
	}
	after, code, err := service.datNamed(ctx, *rom, subjects)
	if err != nil || code != "" {
		return code, err
	}
	before := rom.Identity
	rom.Identity = after
	if err := service.repository.UpdateROM(ctx, *rom); err != nil {
		return "", err
	}
	service.record(ctx, requester, auditdomain.ActionROMUpdated, rom.ID, before.Title, map[string]any{
		"fields": changedIdentityFields(before, after), "source": "dat",
	})
	return "", nil
}

// datNamed returns rom's identity as named after its DAT game, or the code of why it would not
// change: SkipNotVerified or SkipAlreadyNamed.
func (service *Service) datNamed(ctx context.Context, rom romdomain.ROM, subjects []discSubject) (romdomain.ROMIdentity, string, error) {
	game, err := service.verifiedGame(ctx, subjects)
	if err != nil || game == "" {
		return romdomain.ROMIdentity{}, SkipNotVerified, err
	}
	identity := rom.Identity
	identity.Title = datdomain.PlainTitle(game)
	if len(identity.Title) > MaxTitleLength {
		identity.Title = rom.Identity.Title
	}
	if identity.Region == nil {
		if region := datRegion(datdomain.Regions("", game)); region != "" {
			identity.Region = &region
		}
	}
	if identity.Version == nil {
		if revision := datdomain.Revision(game); revision != "" && len(revision) <= MaxVersionLength {
			identity.Version = &revision
		}
	}
	if len(changedIdentityFields(rom.Identity, identity)) == 0 {
		return romdomain.ROMIdentity{}, SkipAlreadyNamed, nil
	}
	identity.IdentifiedBy, identity.Confidence = romdomain.IdentifiedByDAT, datNamedConfidence
	return identity, "", nil
}

// verifiedGame is the DAT game of the first of subjects verified against its platform's DAT,
// or "" when none is.
func (service *Service) verifiedGame(ctx context.Context, subjects []discSubject) (string, error) {
	if service.verifications == nil || len(subjects) == 0 {
		return "", nil
	}
	ids := make([]string, len(subjects))
	for index, subject := range subjects {
		ids[index] = subject.file.ID
	}
	checks, err := service.verifications.FileVerifications(ctx, ids)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		if check, ok := checks[id]; ok && check.Status == string(datdomain.StatusVerified) && strings.TrimSpace(check.Game) != "" {
			return check.Game, nil
		}
	}
	return "", nil
}

// datRegion joins a game's regions as a ROM's region, leaving out those that do not fit.
func datRegion(regions []string) string {
	joined := ""
	for _, region := range regions {
		next := region
		if joined != "" {
			next = joined + ", " + region
		}
		if len(next) > MaxRegionLength {
			break
		}
		joined = next
	}
	return joined
}

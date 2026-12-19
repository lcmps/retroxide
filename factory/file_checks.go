package factory

import (
	"context"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/discs"
)

// fileChecks runs a queued check of a ROM file: against its platform's DAT, then, for a CHD not
// checked yet, against the hashes stored in it.
type fileChecks struct {
	dat   *appdat.Verifier
	discs *discs.Service
}

func (checks fileChecks) Verify(ctx context.Context, romFileID string) error {
	if err := checks.dat.Verify(ctx, romFileID); err != nil {
		return err
	}
	return checks.discs.CheckCHD(ctx, romFileID)
}

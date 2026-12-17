package rom

import (
	"context"
	"log/slog"
	"sort"

	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// PlatformStore moves ROMs between stored platform values.
type PlatformStore interface {
	// StoredPlatforms lists the platform values ROMs carry, as stored.
	StoredPlatforms(ctx context.Context) ([]string, error)
	// MovePlatform moves every ROM stored with platform from to platform to, and returns the
	// files of the ROMs it moved.
	MovePlatform(ctx context.Context, from, to string) ([]string, error)
}

// FileVerifier checks a ROM file against its platform's DAT.
type FileVerifier interface {
	Verify(ctx context.Context, romFileID string) error
}

// MovePlatforms moves ROMs whose platform was stored as a name, as metadata sources report
// them ("Xbox 360", "Sega Mega Drive"), onto the catalog platform the name stands for, so they
// are listed, counted and checked with the platform's other ROMs. A name the catalog does not
// know is left as it is. Each moved ROM's files are checked again against the new platform's
// DAT, and one audit event records the run. It returns how many ROM files went to each
// platform.
func MovePlatforms(ctx context.Context, store PlatformStore, verifier FileVerifier, events audit.Recorder, logger *slog.Logger) (map[string]int, error) {
	if logger == nil {
		logger = slog.Default()
	}
	stored, err := store.StoredPlatforms(ctx)
	if err != nil {
		return nil, err
	}
	moved := map[string]int{}
	var files []string
	for _, value := range stored {
		key := romdomain.PlatformKeyForName(value)
		if _, known := romdomain.PlatformByKey(key); !known || key == value {
			continue
		}
		ids, err := store.MovePlatform(ctx, value, key)
		if err != nil {
			return moved, err
		}
		moved[key] += len(ids)
		files = append(files, ids...)
		logger.InfoContext(ctx, "moved ROMs onto a known platform", "from", value, "platform", key, "files", len(ids))
	}
	if len(files) == 0 {
		return moved, nil
	}
	if verifier != nil {
		for _, id := range files {
			if err := ctx.Err(); err != nil {
				return moved, err
			}
			if err := verifier.Verify(ctx, id); err != nil {
				logger.WarnContext(ctx, "could not check a moved ROM file against its DAT", "rom_file_id", id, "error", err)
			}
		}
	}
	platforms := make([]string, 0, len(moved))
	for platform := range moved {
		platforms = append(platforms, platform)
	}
	sort.Strings(platforms)
	counts := make(map[string]any, len(moved))
	for _, platform := range platforms {
		counts[platform] = moved[platform]
	}
	audit.OrNop(events).Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionROMPlatformsMoved,
		Details: map[string]any{"files": len(files), "platforms": counts},
	})
	return moved, nil
}

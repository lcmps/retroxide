package factory

import (
	"context"
	"log/slog"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/rom"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

const (
	// maintenanceDelay lets startup settle before the first round of maintenance.
	maintenanceDelay = time.Minute
	// maintenanceInterval is how often maintenance runs afterwards.
	maintenanceInterval = 6 * time.Hour
	// unreferencedGrace is how long a stored file may go unreferenced before it is removed. An
	// upload stores its file a moment before recording it, so recent files are left alone.
	unreferencedGrace = time.Hour
	// idleSessionAge is how long an upload sent in parts may go without a new part before it is
	// abandoned and its reserved space freed.
	idleSessionAge = 24 * time.Hour
)

// maintenanceTask is one periodic chore.
type maintenanceTask func(ctx context.Context, logger *slog.Logger)

// runMaintenance runs tasks after maintenanceDelay and then every maintenanceInterval, until
// ctx ends.
func runMaintenance(ctx context.Context, logger *slog.Logger, tasks ...maintenanceTask) {
	timer := time.NewTimer(maintenanceDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		for _, task := range tasks {
			if ctx.Err() != nil {
				return
			}
			task(ctx, logger)
		}
		timer.Reset(maintenanceInterval)
	}
}

// discMaintainer indexes and compresses discs.
type discMaintainer interface {
	IndexPending(ctx context.Context) (int, error)
	CompressPending(ctx context.Context) (int, error)
}

// indexPendingFiles returns a task inspecting files stored before discs were recognized, so
// CHD images already in the library get their tracks indexed.
func indexPendingFiles(discs discMaintainer) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		indexed, err := discs.IndexPending(ctx)
		if err != nil {
			logger.Warn("could not inspect stored files for discs", "error", err, "inspected", indexed)
		} else if indexed > 0 {
			logger.Info("inspected stored files for discs", "files", indexed)
		}
	}
}

// partExpirer forgets disc files uploaded but never assembled.
type partExpirer interface {
	DeleteUploadPartsBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

func expireUploadParts(parts partExpirer) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if expired, err := parts.DeleteUploadPartsBefore(ctx, time.Now().Add(-idleSessionAge)); err != nil {
			logger.Warn("could not expire unassembled disc files", "error", err)
		} else if expired > 0 {
			logger.Info("expired unassembled disc files", "files", expired)
		}
	}
}

// runDiscCompression compresses discs kept as tracks: after startup, whenever a disc is
// uploaded, and with the other maintenance. One disc at a time, so it never takes over a
// small server.
func runDiscCompression(ctx context.Context, logger *slog.Logger, discs discMaintainer, uploaded <-chan struct{}) {
	timer := time.NewTimer(maintenanceDelay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(maintenanceInterval)
		case <-uploaded:
		}
		if compressed, err := discs.CompressPending(ctx); err != nil && ctx.Err() == nil {
			logger.Warn("could not compress discs", "error", err)
		} else if compressed > 0 {
			logger.Info("compressed discs to CHD", "discs", compressed)
		}
	}
}

// sessionExpirer ends idle uploads sent in parts.
type sessionExpirer interface {
	ExpireSessions(ctx context.Context, before time.Time) (int, error)
}

// expireUploadSessions returns a task ending uploads sent in parts that have been idle for
// idleSessionAge, freeing the space reserved for them.
func expireUploadSessions(uploads sessionExpirer) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		expired, err := uploads.ExpireSessions(ctx, time.Now().Add(-idleSessionAge))
		if err != nil {
			logger.Warn("could not expire idle uploads", "error", err)
			return
		}
		if expired > 0 {
			logger.Info("expired idle uploads", "sessions", expired)
		}
	}
}

// sweepUnreferencedFiles returns a task removing stored files that no ROM or image references
// any more, such as a cover and its thumbnail after the cover was replaced, or a file whose
// deletion failed after its ROM was deleted.
func sweepUnreferencedFiles(repositories *persistence.Repositories, files *storage.Pool) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if deleted, err := deletePendingFiles(ctx, repositories, files); err != nil {
			logger.Warn("could not delete files queued while their volume was offline", "error", err, "deleted", deleted)
		} else if deleted > 0 {
			logger.Info("deleted files queued while their volume was offline", "files", deleted)
		}
		removed, err := removeUnreferencedFiles(ctx, repositories, files, time.Now().Add(-unreferencedGrace))
		if err != nil {
			logger.Warn("could not sweep unreferenced files", "error", err, "removed", removed)
			return
		}
		if removed > 0 {
			logger.Info("removed unreferenced files", "files", removed)
		}
	}
}

// removeUnreferencedFiles removes stored files last written before cutoff that nothing
// references, and second copies of files kept on another volume, checking a batch at a time,
// and returns how many it removed. Only online volumes are walked: a volume that cannot be
// reached is never taken for one whose files are gone.
func removeUnreferencedFiles(ctx context.Context, repositories *persistence.Repositories, files *storage.Pool, cutoff time.Time) (int, error) {
	removed := 0
	var batch []storage.StoredKey
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		keys := make([]string, len(batch))
		for index, stored := range batch {
			keys[index] = stored.Key
		}
		referenced, err := repositories.ReferencedStoragePaths(ctx, keys)
		if err != nil {
			return err
		}
		recorded, err := repositories.ObjectVolumes(ctx, keys)
		if err != nil {
			return err
		}
		for _, stored := range batch {
			if !referenced[stored.Key] {
				if files.DeleteFrom(ctx, stored.Volume, stored.Key) == nil {
					removed++
				}
				continue
			}
			home := recorded[stored.Key]
			if home == "" {
				home = storagedomain.MainVolumeID
			}
			if home != stored.Volume {
				if dropped, err := files.DeleteDuplicate(ctx, stored.Volume, stored.Key); err == nil && dropped {
					removed++
				}
			}
		}
		batch = batch[:0]
		return nil
	}
	err := files.WalkKeys(ctx, func(stored storage.StoredKey) error {
		if stored.Modified.After(cutoff) {
			return nil
		}
		batch = append(batch, stored)
		if len(batch) < relocateBatchSize {
			return nil
		}
		return flush()
	})
	if err == nil {
		err = flush()
	}
	return removed, err
}

// pendingDeleteBatch is how many queued deletions are read at a time.
const pendingDeleteBatch = 200

// deletePendingFiles deletes the files whose deletion waited for their volume to come back
// online, and returns how many it deleted.
func deletePendingFiles(ctx context.Context, repositories *persistence.Repositories, files *storage.Pool) (int, error) {
	deleted := 0
	for _, status := range files.Volumes() {
		if !status.Health.Online || status.Volume.Main() {
			continue
		}
		for ctx.Err() == nil {
			keys, err := repositories.PendingDeletes(ctx, status.Volume.ID, pendingDeleteBatch)
			if err != nil {
				return deleted, err
			}
			for _, key := range keys {
				if err := files.DeleteFrom(ctx, status.Volume.ID, key); err != nil {
					return deleted, err
				}
				deleted++
			}
			if len(keys) < pendingDeleteBatch {
				break
			}
		}
	}
	return deleted, ctx.Err()
}

// biosListRefresher downloads a newer list of known BIOS files.
type biosListRefresher interface {
	Refresh(ctx context.Context) (changed bool, err error)
}

// biosRechecker looks unrecognized BIOS files up again.
type biosRechecker interface {
	RecheckUnrecognized(ctx context.Context) (int, error)
}

// refreshBIOSList returns a task refreshing the known BIOS list (at most daily; the list itself
// skips fresh copies) and, when it changed, recognizing BIOS files it did not know before.
func refreshBIOSList(list biosListRefresher, bioses biosRechecker) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		changed, err := list.Refresh(ctx)
		if err != nil {
			logger.Warn("could not refresh the list of known BIOS files", "error", err)
			return
		}
		if !changed {
			return
		}
		recognized, err := bioses.RecheckUnrecognized(ctx)
		if err != nil {
			logger.Warn("could not check BIOS files against the new list", "error", err, "recognized", recognized)
		} else {
			logger.Info("refreshed the list of known BIOS files", "recognized", recognized)
		}
	}
}

// databaseOptimizer refreshes the database's query planner statistics.
type databaseOptimizer interface {
	Optimize(ctx context.Context) error
}

// optimizeDatabase returns a task refreshing the query planner's statistics, so queries keep
// choosing good plans as the library grows.
func optimizeDatabase(database databaseOptimizer) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if err := database.Optimize(ctx); err != nil {
			logger.Warn("could not optimize the database", "error", err)
		}
	}
}

// thumbnailBackfiller makes the missing thumbnails of covers stored before thumbnails existed.
type thumbnailBackfiller interface {
	BackfillThumbnails(ctx context.Context) (int, error)
}

// backfillThumbnails returns a task making every missing cover thumbnail, so library grids
// never scale a cover on first view.
func backfillThumbnails(roms thumbnailBackfiller) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		made, err := roms.BackfillThumbnails(ctx)
		if err != nil {
			logger.Warn("could not make cover thumbnails", "error", err, "made", made)
		} else if made > 0 {
			logger.Info("made cover thumbnails", "thumbnails", made)
		}
	}
}

// auditPruneBatch is how many audit events one statement deletes, so pruning a large backlog
// never holds the table for long.
const auditPruneBatch = 1000

// auditPruner deletes old audit events.
type auditPruner interface {
	DeleteAuditEventsBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error)
}

// pruneAudit returns a task deleting audit events older than retentionDays, a batch at a time;
// a retention of 0 keeps every event.
func pruneAudit(events auditPruner, retentionDays int) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if retentionDays <= 0 {
			return
		}
		cutoff := time.Now().AddDate(0, 0, -retentionDays)
		var pruned int64
		for ctx.Err() == nil {
			deleted, err := events.DeleteAuditEventsBefore(ctx, cutoff, auditPruneBatch)
			pruned += deleted
			if err != nil {
				logger.Warn("could not prune audit events", "error", err, "pruned", pruned)
				return
			}
			if deleted < auditPruneBatch {
				break
			}
		}
		if pruned > 0 {
			logger.Info("pruned audit events", "events", pruned, "retention_days", retentionDays)
		}
	}
}

// webhookDeliveryRetention is how long webhook deliveries are kept, sent or not.
const webhookDeliveryRetention = 14 * 24 * time.Hour

type webhookDeliveryPruner interface {
	DeleteDeliveriesBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

func pruneWebhookDeliveries(deliveries webhookDeliveryPruner) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		pruned, err := deliveries.DeleteDeliveriesBefore(ctx, time.Now().Add(-webhookDeliveryRetention))
		if err != nil {
			logger.Warn("could not prune webhook deliveries", "error", err)
			return
		}
		if pruned > 0 {
			logger.Info("pruned webhook deliveries", "deliveries", pruned)
		}
	}
}

// storageSampler measures the storage volumes and records the day's usage.
type storageSampler interface {
	Sample(ctx context.Context) error
}

// sampleStorage returns a task recording the day's storage usage for the usage history.
func sampleStorage(usage storageSampler) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if err := usage.Sample(ctx); err != nil {
			logger.Warn("could not record storage usage", "error", err)
		}
	}
}

// datRefresher looks for newer DATs.
type datRefresher interface {
	RefreshAll(ctx context.Context, revalidate bool) error
}

// refreshDATs returns a task looking for newer libretro DATs. A cached DAT is only checked with
// libretro once it is a week old, so this refreshes each DAT weekly.
func refreshDATs(importer datRefresher) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if err := importer.RefreshAll(ctx, false); err != nil {
			logger.Warn("could not look for newer DATs", "error", err)
		}
	}
}

// uncheckedVerifier checks files never checked against a DAT.
type uncheckedVerifier interface {
	VerifyUnchecked(ctx context.Context) (int, error)
}

// checkUncheckedFiles returns a task checking files never checked against their platform's DAT,
// such as those stored before DAT checks existed, whose DAT has not changed since.
func checkUncheckedFiles(verifier uncheckedVerifier) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		checked, err := verifier.VerifyUnchecked(ctx)
		if err != nil && ctx.Err() == nil {
			logger.Warn("could not check files against their DATs", "error", err, "checked", checked)
		} else if checked > 0 {
			logger.Info("checked files against their DATs", "files", checked)
		}
	}
}

// movePlatforms returns a task moving ROMs whose platform was stored as a name a metadata
// source reported onto the catalog platform it names, such as "Xbox 360" onto xbox360.
func movePlatforms(store rom.PlatformStore, verifier rom.FileVerifier, events audit.Recorder) maintenanceTask {
	return func(ctx context.Context, logger *slog.Logger) {
		if _, err := rom.MovePlatforms(ctx, store, verifier, events, logger); err != nil && ctx.Err() == nil {
			logger.Warn("could not move ROMs onto known platforms", "error", err)
		}
	}
}

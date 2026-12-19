package persistence

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/jobs"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"gorm.io/gorm"
)

// maxJobsPage bounds a page of the jobs overview.
const maxJobsPage = 100

func clampJobsLimit(limit int) (int, error) {
	if limit < 1 {
		return 0, fault.Validation("limit must be greater than zero")
	}
	return min(limit, maxJobsPage), nil
}

// whereKinds narrows query to the job kinds filter selects; the zero filter keeps every kind.
func whereKinds(query *gorm.DB, filter jobsdomain.KindFilter) *gorm.DB {
	switch {
	case len(filter.Kinds) > 0 && filter.Exclude:
		return query.Where("kind NOT IN ?", filter.Kinds)
	case len(filter.Kinds) > 0:
		return query.Where("kind IN ?", filter.Kinds)
	}
	return query
}

// whereClaim narrows query to the jobs a worker holds (running) or not (queued). A claim older
// than claimTimeout belongs to a worker that stopped, so that job counts as queued again.
func whereClaim(query *gorm.DB, running bool, now time.Time, claimTimeout time.Duration) *gorm.DB {
	expired := sqlTimestamp(now.Add(-claimTimeout))
	if running {
		return query.Where("claimed_at IS NOT NULL AND claimed_at > ?", expired)
	}
	return query.Where("claimed_at IS NULL OR claimed_at <= ?", expired)
}

// ListQueueItems lists queued or running queue jobs of the kinds filter selects, oldest first.
func (repositories *Repositories) ListQueueItems(ctx context.Context, state jobsdomain.State, filter jobsdomain.KindFilter, now time.Time, claimTimeout time.Duration, limit int, cursor *string) (jobsdomain.Page, error) {
	limit, err := clampJobsLimit(limit)
	if err != nil {
		return jobsdomain.Page{}, err
	}
	if state != jobsdomain.StateQueued && state != jobsdomain.StateRunning {
		return jobsdomain.Page{}, fault.Validation("queue jobs are queued or running")
	}
	query := repositories.DB.WithContext(ctx).Model(&JobQueueModel{})
	query = whereClaim(whereKinds(query, filter), state == jobsdomain.StateRunning, now, claimTimeout)
	if cursor != nil {
		after, err := parseQueueID(*cursor)
		if err != nil {
			return jobsdomain.Page{}, fault.Validation("invalid jobs cursor")
		}
		query = query.Where("id > ?", after)
	}
	var models []JobQueueModel
	if err := query.Order("id ASC").Limit(limit + 1).Find(&models).Error; err != nil {
		return jobsdomain.Page{}, databaseError("listing queue jobs", err)
	}
	page := jobsdomain.Page{Items: make([]jobsdomain.Item, 0, min(len(models), limit))}
	if len(models) > limit {
		models = models[:limit]
		next := strconv.FormatUint(models[limit-1].ID, 10)
		page.NextCursor = &next
	}
	subjects := make([]jobSubject, 0, len(models))
	for _, model := range models {
		item := jobsdomain.Item{
			ID: "q:" + strconv.FormatUint(model.ID, 10), Kind: jobsdomain.KindOf(model.Kind), State: state,
			QueueKind: model.Kind, Attempt: model.Attempt,
		}
		if at, err := parseSQLTimestamp(model.CreatedAt); err == nil {
			item.EnqueuedAt = &at
		}
		page.Items = append(page.Items, item)
		subjects = append(subjects, jobSubject{uploadID: model.UploadID, romID: textOrEmpty(model.ROMID), fileID: model.ROMFileID})
	}
	return page, repositories.describeUploadItems(ctx, page.Items, subjects)
}

// ListDeadLetterItems lists queue jobs that failed for good, of the kinds filter selects, newest
// first.
func (repositories *Repositories) ListDeadLetterItems(ctx context.Context, filter jobsdomain.KindFilter, limit int, cursor *string) (jobsdomain.Page, error) {
	limit, err := clampJobsLimit(limit)
	if err != nil {
		return jobsdomain.Page{}, err
	}
	query := whereKinds(repositories.DB.WithContext(ctx).Model(&JobDeadLetterModel{}), filter)
	if cursor != nil {
		before, err := parseQueueID(*cursor)
		if err != nil {
			return jobsdomain.Page{}, fault.Validation("invalid jobs cursor")
		}
		query = query.Where("id < ?", before)
	}
	var models []JobDeadLetterModel
	if err := query.Order("id DESC").Limit(limit + 1).Find(&models).Error; err != nil {
		return jobsdomain.Page{}, databaseError("listing failed jobs", err)
	}
	page := jobsdomain.Page{Items: make([]jobsdomain.Item, 0, min(len(models), limit))}
	if len(models) > limit {
		models = models[:limit]
		next := strconv.FormatUint(models[limit-1].ID, 10)
		page.NextCursor = &next
	}
	subjects := make([]jobSubject, 0, len(models))
	for _, model := range models {
		item := jobsdomain.Item{
			ID: "dl:" + strconv.FormatUint(model.ID, 10), Kind: jobsdomain.KindOf(model.Kind), State: jobsdomain.StateFailed,
			QueueKind: model.Kind, Attempt: model.Attempt, Reason: model.Reason,
		}
		if at, err := parseSQLTimestamp(model.DeadLetteredAt); err == nil {
			item.FailedAt = &at
		}
		page.Items = append(page.Items, item)
		subjects = append(subjects, jobSubject{uploadID: model.UploadID, romID: textOrEmpty(model.ROMID), fileID: model.ROMFileID})
	}
	return page, repositories.describeUploadItems(ctx, page.Items, subjects)
}

// jobSubject is what a queue job is about: an upload, or (for jobs such as fetching a ROM's
// metadata again) a ROM. fileID is the file it works on, which is all that checking a stored file
// names.
type jobSubject struct {
	uploadID, romID, fileID string
}

// describeUploadItems fills in what each item is about: its upload's filename, uploader and ROM,
// or, for a job about a ROM, that ROM and its owner. A job naming neither, or whose upload is
// gone, is described by the ROM using its file. subjects[i] is items[i]'s; what was since deleted
// leaves those details empty.
func (repositories *Repositories) describeUploadItems(ctx context.Context, items []jobsdomain.Item, subjects []jobSubject) error {
	if len(subjects) == 0 {
		return nil
	}
	uploads := make([]string, 0, len(subjects))
	romIDs := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		if subject.romID != "" {
			romIDs = append(romIDs, subject.romID)
		} else {
			uploads = append(uploads, subject.uploadID)
		}
	}
	var models []UploadModel
	if len(uploads) > 0 {
		if err := repositories.DB.WithContext(ctx).Where("id IN ?", uploads).Find(&models).Error; err != nil {
			return databaseError("describing jobs' uploads", err)
		}
	}
	byID := make(map[string]UploadModel, len(models))
	for _, model := range models {
		byID[model.ID] = model
		if model.ROMID != nil {
			romIDs = append(romIDs, *model.ROMID)
		}
	}
	roms, err := repositories.romsByID(ctx, romIDs)
	if err != nil {
		return err
	}
	for index, subject := range subjects {
		if subject.romID != "" {
			if rom, ok := roms[subject.romID]; ok {
				items[index].ROMID, items[index].ROMTitle, items[index].Platform = rom.ID, rom.Title, rom.Platform
				items[index].UploaderID = rom.UploaderID
			}
			continue
		}
		upload, ok := byID[subject.uploadID]
		if !ok {
			continue
		}
		items[index].Filename, items[index].UploaderID = upload.OriginalFilename, upload.UploaderID
		if upload.ROMID != nil {
			if rom, ok := roms[*upload.ROMID]; ok {
				items[index].ROMID, items[index].ROMTitle, items[index].Platform = rom.ID, rom.Title, rom.Platform
			}
		}
	}
	files := make([]string, len(items))
	for index, subject := range subjects {
		if items[index].ROMID == "" && items[index].Filename == "" {
			files[index] = subject.fileID
		}
	}
	return repositories.describeFileItems(ctx, items, files)
}

type jobROM struct {
	ID, Title, Platform, UploaderID string
}

func (repositories *Repositories) romsByID(ctx context.Context, ids []string) (map[string]jobROM, error) {
	roms := map[string]jobROM{}
	if len(ids) == 0 {
		return roms, nil
	}
	var rows []jobROM
	if err := repositories.DB.WithContext(ctx).Model(&ROMModel{}).Select("id, title, platform, uploader_id").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, databaseError("describing jobs' ROMs", err)
	}
	for _, row := range rows {
		roms[row.ID] = row
	}
	return roms, nil
}

// nameUploaders fills in each item's uploader's email, for uploaders that still have accounts.
func (repositories *Repositories) nameUploaders(ctx context.Context, items []jobsdomain.Item) error {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.UploaderID != "" {
			ids = append(ids, item.UploaderID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var users []UserModel
	if err := repositories.DB.WithContext(ctx).Select("id, email").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return databaseError("naming jobs' uploaders", err)
	}
	emails := make(map[string]string, len(users))
	for _, user := range users {
		emails[user.ID] = user.Email
	}
	for index := range items {
		items[index].UploaderName = emails[items[index].UploaderID]
	}
	return nil
}

// compressibleFormats are the formats a disc waiting to be compressed is kept in; a CHD waits to
// be compressed again. A file still pending waits for its tracks to be read first.
var compressibleFormats = []string{string(romdomain.FormatTracks), string(romdomain.FormatFile), string(romdomain.FormatCHD), string(romdomain.FormatDVD)}

// ListCompressionItems lists discs waiting to be compressed (queued, oldest first), or whose
// compression failed (failed, newest first). The disc being compressed is listed as queued:
// the caller knows which one it is.
func (repositories *Repositories) ListCompressionItems(ctx context.Context, state jobsdomain.State, limit int, cursor *string) (jobsdomain.Page, error) {
	limit, err := clampJobsLimit(limit)
	if err != nil {
		return jobsdomain.Page{}, err
	}
	query := repositories.DB.WithContext(ctx).Model(&ROMFileModel{}).Select("id, compress_failed_reason, compress_failed_at")
	switch state {
	case jobsdomain.StateQueued:
		query = query.Where("format IN ? AND compress_requested = ?", compressibleFormats, true).Order("id ASC")
		if cursor != nil {
			query = query.Where("id > ?", *cursor)
		}
	case jobsdomain.StateFailed:
		query = query.Where("compress_failed_reason IS NOT NULL").Order("compress_failed_at DESC").Order("id DESC")
		if cursor != nil {
			at, id, ok := strings.Cut(*cursor, "|")
			if !ok {
				return jobsdomain.Page{}, fault.Validation("invalid jobs cursor")
			}
			query = query.Where("compress_failed_at < ? OR (compress_failed_at = ? AND id < ?)", at, at, id)
		}
	default:
		return jobsdomain.Page{}, fault.Validation("compressions are listed as queued or failed")
	}
	var models []ROMFileModel
	if err := query.Limit(limit + 1).Find(&models).Error; err != nil {
		return jobsdomain.Page{}, databaseError("listing compressions", err)
	}
	page := jobsdomain.Page{Items: make([]jobsdomain.Item, 0, min(len(models), limit))}
	if len(models) > limit {
		models = models[:limit]
		last := models[limit-1]
		next := last.ID
		if state == jobsdomain.StateFailed {
			next = failedCursor(last)
		}
		page.NextCursor = &next
	}
	ids := make([]string, 0, len(models))
	for _, model := range models {
		item := jobsdomain.Item{ID: "cmp:" + model.ID, Kind: jobsdomain.KindCompress, State: state}
		if state == jobsdomain.StateFailed {
			item.Reason = textOrEmpty(model.CompressFailedReason)
			if model.CompressFailedAt != nil {
				if at, err := parseSQLTimestamp(*model.CompressFailedAt); err == nil {
					item.FailedAt = &at
				}
			}
		}
		page.Items = append(page.Items, item)
		ids = append(ids, model.ID)
	}
	return page, repositories.describeFileItems(ctx, page.Items, ids)
}

// failedCursor is the keyset position of a failed compression: when it failed, then its ID.
func failedCursor(model ROMFileModel) string {
	at := ""
	if model.CompressFailedAt != nil {
		if parsed, err := parseSQLTimestamp(*model.CompressFailedAt); err == nil {
			at = sqlTimestamp(parsed)
		}
	}
	return at + "|" + model.ID
}

// DescribeCompression returns the compression item for one file, as ListCompressionItems would,
// for the disc being compressed.
func (repositories *Repositories) DescribeCompression(ctx context.Context, romFileID string, state jobsdomain.State) (jobsdomain.Item, error) {
	items := []jobsdomain.Item{{ID: "cmp:" + romFileID, Kind: jobsdomain.KindCompress, State: state}}
	err := repositories.describeFileItems(ctx, items, []string{romFileID})
	return items[0], err
}

// describeFileItems fills in the ROM using each file (the oldest, when several users' ROMs share
// it) and the disc's filename, and names every item's uploader. files[i] is items[i]'s file ID, or
// "" to leave the item as it is.
func (repositories *Repositories) describeFileItems(ctx context.Context, items []jobsdomain.Item, files []string) error {
	positions := make(map[string][]int, len(files))
	for position, id := range files {
		if id != "" {
			positions[id] = append(positions[id], position)
		}
	}
	if len(positions) == 0 {
		return repositories.nameUploaders(ctx, items)
	}
	var rows []struct {
		ROMFileID  string
		ROMID      string
		Filename   string
		Title      string
		Platform   string
		UploaderID string
	}
	if err := repositories.DB.WithContext(ctx).Table("rom_disc AS d").
		Select("d.rom_file_id, d.rom_id, d.filename, r.title, r.platform, r.uploader_id").
		Joins("JOIN rom AS r ON r.id = d.rom_id").
		Where("d.rom_file_id IN ?", slices.Collect(maps.Keys(positions))).Order("d.rom_id ASC").Scan(&rows).Error; err != nil {
		return databaseError("describing compressions' ROMs", err)
	}
	for _, row := range rows {
		for _, position := range positions[row.ROMFileID] {
			item := &items[position]
			if item.ROMID != "" {
				continue
			}
			item.ROMID, item.ROMTitle, item.Platform = row.ROMID, row.Title, row.Platform
			item.Filename, item.UploaderID = row.Filename, row.UploaderID
		}
	}
	return repositories.nameUploaders(ctx, items)
}

// CountJobs counts the background work in each state, by kind. Compressions are counted as
// queued or failed; the caller moves the one running.
func (repositories *Repositories) CountJobs(ctx context.Context, now time.Time, claimTimeout time.Duration) (jobsdomain.Summary, error) {
	db := repositories.DB.WithContext(ctx)
	summary := jobsdomain.NewSummary()
	var queued []struct {
		Kind    string
		Running int
		Count   int
	}
	expired := sqlTimestamp(now.Add(-claimTimeout))
	if err := db.Model(&JobQueueModel{}).
		Select("kind, CASE WHEN claimed_at IS NOT NULL AND claimed_at > ? THEN 1 ELSE 0 END AS running, COUNT(*) AS count", expired).
		Group("kind, running").Scan(&queued).Error; err != nil {
		return nil, databaseError("counting queue jobs", err)
	}
	for _, row := range queued {
		state := jobsdomain.StateQueued
		if row.Running == 1 {
			state = jobsdomain.StateRunning
		}
		summary[state][jobsdomain.KindOf(row.Kind)] += row.Count
	}
	var failed []struct {
		Kind  string
		Count int
	}
	if err := db.Model(&JobDeadLetterModel{}).Select("kind, COUNT(*) AS count").Group("kind").Scan(&failed).Error; err != nil {
		return nil, databaseError("counting failed jobs", err)
	}
	for _, row := range failed {
		summary[jobsdomain.StateFailed][jobsdomain.KindOf(row.Kind)] += row.Count
	}
	var waiting, broken int64
	if err := db.Model(&ROMFileModel{}).Where("format IN ? AND compress_requested = ?", compressibleFormats, true).Count(&waiting).Error; err != nil {
		return nil, databaseError("counting compressions", err)
	}
	if err := db.Model(&ROMFileModel{}).Where("compress_failed_reason IS NOT NULL").Count(&broken).Error; err != nil {
		return nil, databaseError("counting failed compressions", err)
	}
	summary[jobsdomain.StateQueued][jobsdomain.KindCompress] = int(waiting)
	summary[jobsdomain.StateFailed][jobsdomain.KindCompress] = int(broken)
	return summary, nil
}

// FindQueueJob returns the queued job id, or nil if it is gone.
func (repositories *Repositories) FindQueueJob(ctx context.Context, id string, now time.Time, claimTimeout time.Duration) (*jobsdomain.QueueJob, error) {
	numeric, err := parseQueueID(id)
	if err != nil {
		return nil, fault.Validation("invalid job id")
	}
	var models []JobQueueModel
	if err := repositories.DB.WithContext(ctx).Where("id = ?", numeric).Limit(1).Find(&models).Error; err != nil {
		return nil, databaseError("finding queue job", err)
	}
	if len(models) == 0 {
		return nil, nil
	}
	expired := sqlTimestamp(now.Add(-claimTimeout))
	running := false
	if models[0].ClaimedAt != nil {
		if claimed, err := parseSQLTimestamp(*models[0].ClaimedAt); err == nil {
			running = sqlTimestamp(claimed) > expired
		}
	}
	return &jobsdomain.QueueJob{ID: id, Kind: models[0].Kind, Running: running}, nil
}

// CancelQueuedJob removes queued job id if no worker holds it and its kind may be cancelled,
// and reports whether it did. The check is part of the delete, so a job claimed meanwhile stays.
func (repositories *Repositories) CancelQueuedJob(ctx context.Context, id string, now time.Time, claimTimeout time.Duration) (bool, error) {
	numeric, err := parseQueueID(id)
	if err != nil {
		return false, fault.Validation("invalid job id")
	}
	filter, _ := jobsdomain.QueueFilter(jobsdomain.KindScrape)
	query := whereClaim(repositories.DB.WithContext(ctx).Where("id = ?", numeric).Where("kind IN ?", filter.Kinds), false, now, claimTimeout)
	result := query.Delete(&JobQueueModel{})
	if result.Error != nil {
		return false, databaseError("cancelling queue job", result.Error)
	}
	return result.RowsAffected == 1, nil
}

// DeleteDeadLetters removes failed jobs of the kinds filter selects: those in ids, or all of
// them when ids is nil. It returns how many it removed.
func (repositories *Repositories) DeleteDeadLetters(ctx context.Context, filter jobsdomain.KindFilter, ids []string) (int64, error) {
	query := whereKinds(repositories.DB.WithContext(ctx), filter)
	if ids != nil {
		numeric := make([]uint64, 0, len(ids))
		for _, id := range ids {
			value, err := parseQueueID(id)
			if err != nil {
				return 0, fault.Validation("invalid job id")
			}
			numeric = append(numeric, value)
		}
		if len(numeric) == 0 {
			return 0, nil
		}
		query = query.Where("id IN ?", numeric)
	} else {
		// GORM refuses a delete without conditions; this one is meant to match every row.
		query = query.Where("1 = 1")
	}
	result := query.Delete(&JobDeadLetterModel{})
	if result.Error != nil {
		return 0, databaseError("removing failed jobs", result.Error)
	}
	return result.RowsAffected, nil
}

// retryBatch is how many failed jobs RetryDeadLetters reads at a time.
const retryBatch = 100

// RetryDeadLetters queues again up to limit failed jobs of the kinds filter selects, each in its
// own transaction, and returns how many it queued. A job another call retried first is skipped.
func (repositories *Repositories) RetryDeadLetters(ctx context.Context, filter jobsdomain.KindFilter, limit int) (int, error) {
	retried := uint64(0)
	var after uint64
	for retried < uint64(limit) {
		var ids []uint64
		query := whereKinds(repositories.DB.WithContext(ctx).Model(&JobDeadLetterModel{}), filter).Where("id > ?", after)
		if err := query.Order("id ASC").Limit(retryBatch).Pluck("id", &ids).Error; err != nil {
			return int(retried), databaseError("listing failed jobs to retry", err)
		}
		if len(ids) == 0 {
			break
		}
		for _, id := range ids {
			after = id
			ok, err := repositories.RetryDeadLetter(ctx, strconv.FormatUint(id, 10))
			if err != nil {
				return int(retried), fmt.Errorf("retrying failed job %d: %w", id, err)
			}
			if ok {
				retried++
				if retried == uint64(limit) {
					break
				}
			}
		}
	}
	return int(retried), nil
}

var _ jobs.OverviewStore = (*Repositories)(nil)

// DescribeJobSubject names what a job is about: its ROM's title, or else its upload's filename.
func (repositories *Repositories) DescribeJobSubject(ctx context.Context, payload jobsdomain.Payload) (string, string) {
	romID := payload.ROMID
	var filename string
	if romID == "" && payload.UploadID != "" {
		var upload UploadModel
		if err := repositories.DB.WithContext(ctx).Select("original_filename, rom_id").Where("id = ?", payload.UploadID).Take(&upload).Error; err == nil {
			filename = upload.OriginalFilename
			romID = textOrEmpty(upload.ROMID)
		}
	}
	if romID != "" {
		if roms, err := repositories.romsByID(ctx, []string{romID}); err == nil {
			if rom, ok := roms[romID]; ok {
				return rom.ID, rom.Title
			}
		}
	}
	if filename == "" && payload.ROMFileID != "" {
		items := make([]jobsdomain.Item, 1)
		if err := repositories.describeFileItems(ctx, items, []string{payload.ROMFileID}); err == nil {
			return items[0].ROMID, items[0].ROMTitle
		}
	}
	return "", filename
}

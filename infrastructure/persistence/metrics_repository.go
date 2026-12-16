package persistence

import "context"

// MetricCounts are the library totals monitoring reads.
type MetricCounts struct {
	ROMs, ROMFiles, ROMBytes, Users    int64
	UploadSessions, UploadSessionBytes int64
	DeadLetters                        int64
	// CompressionsQueued counts discs waiting to be compressed; CompressionsFailed those whose
	// last compression failed.
	CompressionsQueued, CompressionsFailed int64
	JobsQueued                             map[string]int64
	// WebhooksPending counts deliveries waiting to be sent; WebhooksFailed those given up on.
	WebhooksPending, WebhooksFailed int64
	// DATFiles counts active DATs by source; ROMFilesByDATStatus counts files by their last check
	// against a DAT, "pending" for those not checked yet.
	DATFiles, ROMFilesByDATStatus map[string]int64
}

// CountForMetrics reads the library totals, a handful of aggregate queries.
func (repositories *Repositories) CountForMetrics(ctx context.Context) (MetricCounts, error) {
	db := repositories.DB.WithContext(ctx)
	counts := MetricCounts{JobsQueued: map[string]int64{}, DATFiles: map[string]int64{}, ROMFilesByDATStatus: map[string]int64{}}
	var grouped []struct {
		Key   *string `gorm:"column:key"`
		Count int64   `gorm:"column:count"`
	}
	countBy := func(target map[string]int64, empty string) {
		for _, row := range grouped {
			key := empty
			if row.Key != nil {
				key = *row.Key
			}
			target[key] += row.Count
		}
		grouped = nil
	}
	var files struct {
		Count int64 `gorm:"column:count"`
		Bytes int64 `gorm:"column:bytes"`
	}
	var sessions struct {
		Count int64 `gorm:"column:count"`
		Bytes int64 `gorm:"column:bytes"`
	}
	var queued []struct {
		Kind  string `gorm:"column:kind"`
		Count int64  `gorm:"column:count"`
	}
	for _, query := range []func() error{
		func() error { return db.Model(&ROMModel{}).Count(&counts.ROMs).Error },
		func() error { return db.Model(&UserModel{}).Count(&counts.Users).Error },
		func() error { return db.Model(&JobDeadLetterModel{}).Count(&counts.DeadLetters).Error },
		func() error {
			return db.Model(&ROMFileModel{}).Where("format IN ? AND compress_requested = ?", compressibleFormats, true).Count(&counts.CompressionsQueued).Error
		},
		func() error {
			return db.Model(&ROMFileModel{}).Where("compress_failed_reason IS NOT NULL").Count(&counts.CompressionsFailed).Error
		},
		func() error {
			return db.Model(&ROMFileModel{}).Select("COUNT(*) AS count, COALESCE(SUM(size), 0) AS bytes").Scan(&files).Error
		},
		func() error {
			return db.Model(&UploadSessionModel{}).Select("COUNT(*) AS count, COALESCE(SUM(size), 0) AS bytes").Scan(&sessions).Error
		},
		func() error {
			return db.Model(&JobQueueModel{}).Select("kind, COUNT(*) AS count").Group("kind").Scan(&queued).Error
		},
		func() error {
			err := db.Model(&DATFileModel{}).Select("source AS `key`, COUNT(*) AS count").Where("state = ?", "active").Group("source").Scan(&grouped).Error
			countBy(counts.DATFiles, "")
			return err
		},
		func() error {
			err := db.Model(&ROMFileModel{}).Select("dat_status AS `key`, COUNT(*) AS count").Group("dat_status").Scan(&grouped).Error
			countBy(counts.ROMFilesByDATStatus, "pending")
			return err
		},
		func() error {
			pending, failed, err := repositories.CountDeliveries(ctx)
			counts.WebhooksPending, counts.WebhooksFailed = int64(pending), int64(failed)
			return err
		},
	} {
		if err := query(); err != nil {
			return MetricCounts{}, databaseError("counting for metrics", err)
		}
	}
	counts.ROMFiles, counts.ROMBytes = files.Count, files.Bytes
	counts.UploadSessions, counts.UploadSessionBytes = sessions.Count, sessions.Bytes
	for _, row := range queued {
		counts.JobsQueued[row.Kind] = row.Count
	}
	return counts, nil
}

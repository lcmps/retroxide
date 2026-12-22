package observability

import (
	"context"
	"log/slog"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/application/uploads"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

// AuditLogger writes upload and download events to the log, and passes uploads on to a
// recorder. Downloads are only logged: they are too frequent to keep.
type AuditLogger struct {
	logger   *slog.Logger
	recorder audit.Recorder
}

func NewAuditLogger(logger *slog.Logger) *AuditLogger {
	if logger == nil {
		logger = slog.Default()
	}
	return &AuditLogger{logger: logger, recorder: audit.Nop}
}

// WithRecorder passes upload events on to recorder as well.
func (auditLogger *AuditLogger) WithRecorder(recorder audit.Recorder) *AuditLogger {
	auditLogger.recorder = audit.OrNop(recorder)
	return auditLogger
}

func (auditLogger *AuditLogger) UploadAccepted(ctx context.Context, uploadID, romFileID, sha256 string, sizeBytes uint64) {
	auditLogger.logger.InfoContext(ctx, "audit event",
		"event", "audit",
		"action", "upload_accepted",
		"upload_id", uploadID,
		"rom_file_id", romFileID,
		"sha256_prefix", sha256Prefix(sha256),
		"size_bytes", sizeBytes,
	)
	auditLogger.recorder.Record(ctx, auditdomain.Event{
		Action:     auditdomain.ActionUploadAccepted,
		TargetType: auditdomain.TargetROMFile,
		TargetID:   romFileID,
		Details:    map[string]any{"upload_id": uploadID, "sha256_prefix": sha256Prefix(sha256), "size_bytes": sizeBytes},
	})
}

func (auditLogger *AuditLogger) DuplicateUpload(ctx context.Context, romFileID, sha256 string) {
	auditLogger.logger.InfoContext(ctx, "audit event",
		"event", "audit",
		"action", "upload_rejected_duplicate_hash",
		"rom_file_id", romFileID,
		"sha256_prefix", sha256Prefix(sha256),
	)
	auditLogger.recorder.Record(ctx, auditdomain.Event{
		Action:     auditdomain.ActionUploadDuplicate,
		TargetType: auditdomain.TargetROMFile,
		TargetID:   romFileID,
		Details:    map[string]any{"sha256_prefix": sha256Prefix(sha256)},
	})
}

func (auditLogger *AuditLogger) DownloadServed(ctx context.Context, romID, romFileID, sha256 string, sizeBytes uint64) {
	auditLogger.logger.InfoContext(ctx, "audit event",
		"event", "audit",
		"action", "download_served",
		"rom_id", romID,
		"rom_file_id", romFileID,
		"sha256_prefix", sha256Prefix(sha256),
		"size_bytes", sizeBytes,
	)
}

func sha256Prefix(value string) string {
	const prefixLength = 12
	if len(value) <= prefixLength {
		return value
	}
	return value[:prefixLength]
}

var _ uploads.UploadAudit = (*AuditLogger)(nil)
var _ rom.Audit = (*AuditLogger)(nil)

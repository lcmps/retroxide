package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
)

func TestAuditLoggerWritesRustCompatibleFields(t *testing.T) {
	var output bytes.Buffer
	logger := NewAuditLogger(slog.New(slog.NewJSONHandler(&output, nil)))
	sha256 := strings.Repeat("a", 64)
	logger.UploadAccepted(context.Background(), "upl-1", "rf-1", sha256, 123)

	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["event"] != "audit" || record["action"] != "upload_accepted" || record["upload_id"] != "upl-1" || record["rom_file_id"] != "rf-1" {
		t.Fatalf("audit record = %#v", record)
	}
	if record["sha256_prefix"] != strings.Repeat("a", 12) || record["size_bytes"] != float64(123) {
		t.Fatalf("audit hashes/size = %#v", record)
	}
}

type recordedEvents []auditdomain.Event

func (events *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	*events = append(*events, event)
}

func TestUploadsAreRecorded(t *testing.T) {
	var events recordedEvents
	logger := NewAuditLogger(slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))).WithRecorder(&events)
	sha256 := strings.Repeat("b", 64)
	logger.UploadAccepted(context.Background(), "upl-1", "rf-1", sha256, 99)
	logger.DuplicateUpload(context.Background(), "rf-1", sha256)
	if len(events) != 2 || events[0].Action != auditdomain.ActionUploadAccepted || events[1].Action != auditdomain.ActionUploadDuplicate ||
		events[0].TargetID != "rf-1" || events[0].Details["sha256_prefix"] != strings.Repeat("b", 12) || events[0].Details["upload_id"] != "upl-1" {
		t.Fatalf("events = %+v", events)
	}
}

func TestDownloadIsNotPersisted(t *testing.T) {
	var events recordedEvents
	var output bytes.Buffer
	logger := NewAuditLogger(slog.New(slog.NewJSONHandler(&output, nil))).WithRecorder(&events)
	logger.DownloadServed(context.Background(), "rom-1", "rf-1", strings.Repeat("c", 64), 7)
	if len(events) != 0 {
		t.Fatalf("download recorded: %+v", events)
	}
	if !strings.Contains(output.String(), "download_served") {
		t.Fatalf("download no longer logged: %q", output.String())
	}
}

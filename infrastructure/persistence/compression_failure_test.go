package persistence

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCompressionFailures(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseCompressionFailures(t, ctx, repositories, "cf")
}

// exerciseCompressionFailures records, reads, re-requests and clears failures on fresh files
// named with prefix, so it can run against a shared MySQL database too.
func exerciseCompressionFailures(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	first := seedDiscFile(t, repositories, ctx, prefix+"-a", 1)
	second := seedDiscFile(t, repositories, ctx, prefix+"-b", 1)
	if err := repositories.SetCompressRequested(ctx, first.ID, true); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 15, 9, 30, 0, 0, time.UTC)
	for _, id := range []string{first.ID, second.ID} {
		if err := repositories.SetCompressionFailed(ctx, id, "verification failed", at); err != nil {
			t.Fatal(err)
		}
	}
	file, err := repositories.FindROMFileByID(ctx, first.ID)
	if err != nil || file == nil {
		t.Fatalf("file = %v, %v", file, err)
	}
	if file.CompressRequested || file.CompressFailedReason == nil || *file.CompressFailedReason != "verification failed" {
		t.Fatalf("after a failure: requested=%v reason=%v", file.CompressRequested, file.CompressFailedReason)
	}
	if file.CompressFailedAt == nil || !file.CompressFailedAt.Equal(at) {
		t.Fatalf("failed at = %v, want %v", file.CompressFailedAt, at)
	}

	// Asking again clears the failure; dropping a request leaves a failure alone.
	if err := repositories.SetCompressRequested(ctx, first.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCompressRequested(ctx, second.ID, false); err != nil {
		t.Fatal(err)
	}
	if file, _ = repositories.FindROMFileByID(ctx, first.ID); !file.CompressRequested || file.CompressFailedReason != nil || file.CompressFailedAt != nil {
		t.Fatalf("re-requested: requested=%v reason=%v at=%v", file.CompressRequested, file.CompressFailedReason, file.CompressFailedAt)
	}
	if file, _ = repositories.FindROMFileByID(ctx, second.ID); file.CompressFailedReason == nil {
		t.Fatal("dropping a request cleared the failure")
	}

	if cleared, err := repositories.ClearCompressionFailures(ctx, []string{}); err != nil || cleared != 0 {
		t.Fatalf("clearing none = %d, %v", cleared, err)
	}
	if cleared, err := repositories.ClearCompressionFailures(ctx, []string{second.ID}); err != nil || cleared != 1 {
		t.Fatalf("clearing one = %d, %v", cleared, err)
	}
	if file, _ = repositories.FindROMFileByID(ctx, second.ID); file.CompressFailedReason != nil || file.CompressFailedAt != nil {
		t.Fatal("the failure was not cleared")
	}
	if err := repositories.SetCompressionFailed(ctx, second.ID, fmt.Sprintf("again %s", prefix), at); err != nil {
		t.Fatal(err)
	}
	if cleared, err := repositories.ClearCompressionFailures(ctx, nil); err != nil || cleared < 1 {
		t.Fatalf("clearing all = %d, %v", cleared, err)
	}
}

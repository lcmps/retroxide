package factory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/fault"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	romhash "github.com/lcmps/retroxide/infrastructure/hash"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// workDirsLeft lists the work folders left in files' root.
func workDirsLeft(t *testing.T, files *storage.Filesystem) []string {
	t.Helper()
	probe, err := files.WorkDir()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(probe)
	if err := os.Remove(probe); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".work-") {
			left = append(left, entry.Name())
		}
	}
	return left
}

// Cancelling the disc being compressed keeps it as it was, drops its request without calling it
// a failure, and moves on to the next disc.
func TestCancelRunningCompressionKeepsTracks(t *testing.T) {
	ctx := context.Background()
	var service *discs.Service
	cancelledID := ""
	service, repositories, files := compressionFixture(t, compressorFunc(func(ctx context.Context, sheet, output string, progress func(done, total uint64)) error {
		if cancelledID == "" {
			id, _, running := service.Compressing()
			if !running {
				t.Fatal("no disc reported as compressing")
			}
			cancelledID = id
			progress(1, 10)
			if outcome, err := service.CancelCompression(ctx, id); err != nil || outcome != jobsdomain.CancelStopping {
				t.Fatalf("CancelCompression() = %q, %v; want cancelling", outcome, err)
			}
		}
		return discimage.NewCompressor().Compress(ctx, sheet, output, progress)
	}))
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	cue, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	iso := storeISO(t, repositories, files, isoImage(64), "psx")
	if err := service.RequestCompression(ctx, iso); err != nil {
		t.Fatal(err)
	}
	before := map[string]romdomain.FileFormat{cue.ID: cue.Format, iso.ID: iso.Format}

	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 1 {
		t.Fatalf("CompressPending() = %d, %v; want the other disc compressed", compressed, err)
	}
	for id, format := range before {
		file, err := repositories.FindROMFileByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if file.CompressRequested || file.CompressFailedReason != nil {
			t.Errorf("%s: requested=%v reason=%v, want neither", id, file.CompressRequested, file.CompressFailedReason)
		}
		if id == cancelledID && file.Format != format {
			t.Errorf("the cancelled disc became %s", file.Format)
		}
		if id != cancelledID && file.Format == format {
			t.Errorf("the disc after the cancelled one was not compressed")
		}
	}
	if cancelledID == cue.ID {
		checkStillTracks(t, service, repositories, cue.ID, "Game.cue", parts)
	}
	if _, _, running := service.Compressing(); running {
		t.Error("a disc still reports as compressing")
	}
	if left := workDirsLeft(t, files); len(left) != 0 {
		t.Errorf("work folders left behind: %v", left)
	}
}

// adoptHook runs after a CHD is adopted into storage.
type adoptHook struct {
	*storage.Filesystem
	after func()
}

func (hook adoptHook) Adopt(ctx context.Context, path, contentAddress string) (string, error) {
	key, err := hook.Filesystem.Adopt(ctx, path, contentAddress)
	if err == nil {
		hook.after()
	}
	return key, err
}

// A cancel arriving once the CHD is kept is too late: the disc stays compressed.
func TestCancelAfterAdoptIsTooLate(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	var service *discs.Service
	var outcome jobsdomain.CancelOutcome
	var file romdomain.ROMFile
	hook := adoptHook{Filesystem: files, after: func() {
		var err error
		if outcome, err = service.CancelCompression(ctx, file.ID); err != nil {
			t.Error(err)
		}
	}}
	service = discs.NewService(repositories, hook, romhash.New(), discimage.NewImages(romhash.New()), discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	var err error
	if file, err = service.Assemble(ctx, "Game.cue", sheet, parts, true); err != nil {
		t.Fatal(err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 1 {
		t.Fatalf("CompressPending() = %d, %v; want the disc compressed", compressed, err)
	}
	if outcome != jobsdomain.CancelStopping {
		t.Errorf("cancel during the swap = %q, want cancelling (it was still running)", outcome)
	}
	stored, _ := repositories.FindROMFileByID(ctx, file.ID)
	if stored.Format != romdomain.FormatCHD || stored.CompressFailedReason != nil {
		t.Fatalf("after a late cancel: format %s, reason %v; want a CHD and no failure", stored.Format, stored.CompressFailedReason)
	}
	if outcome, err := service.CancelCompression(ctx, file.ID); err != nil || outcome != jobsdomain.CancelCompleted {
		t.Errorf("cancelling a compressed disc = %q, %v; want completed", outcome, err)
	}
}

func TestCancelWaitingCompression(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	iso := storeISO(t, repositories, files, isoImage(64), "psx")
	if _, err := service.CancelCompression(ctx, iso.ID); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("cancelling a disc never asked = %v, want not found", err)
	}
	if err := service.RequestCompression(ctx, iso); err != nil {
		t.Fatal(err)
	}
	if outcome, err := service.CancelCompression(ctx, iso.ID); err != nil || outcome != jobsdomain.CancelCancelled {
		t.Fatalf("CancelCompression() = %q, %v; want cancelled", outcome, err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 0 {
		t.Fatalf("CompressPending() = %d, %v; want nothing to do", compressed, err)
	}
	if _, err := service.CancelCompression(ctx, "rf_missing"); !fault.IsCode(err, fault.CodeNotFound) {
		t.Errorf("cancelling an unknown file = %v, want not found", err)
	}
}

func TestFailedCompressionIsRecorded(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, compressorFunc(func(context.Context, string, string, func(uint64, uint64)) error {
		return errors.New("broken: " + strings.Repeat("é", 800))
	}))
	iso := storeISO(t, repositories, files, isoImage(64), "psx")
	if err := service.RequestCompression(ctx, iso); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompressPending(ctx); err != nil {
		t.Fatal(err)
	}
	stored, _ := repositories.FindROMFileByID(ctx, iso.ID)
	if stored.CompressRequested || stored.CompressFailedReason == nil || stored.CompressFailedAt == nil {
		t.Fatalf("after failing: requested %v, reason %v, at %v", stored.CompressRequested, stored.CompressFailedReason, stored.CompressFailedAt)
	}
	reason := *stored.CompressFailedReason
	if !strings.HasPrefix(reason, "broken: ") || len(reason) > 1000 || !utf8.ValidString(reason) {
		t.Errorf("reason = %d bytes, valid %v", len(reason), utf8.ValidString(reason))
	}
	if err := service.RequestCompressionByID(ctx, iso.ID); err != nil {
		t.Fatal(err)
	}
	if stored, _ = repositories.FindROMFileByID(ctx, iso.ID); !stored.CompressRequested || stored.CompressFailedReason != nil {
		t.Errorf("asking again: requested %v, reason %v", stored.CompressRequested, stored.CompressFailedReason)
	}
}

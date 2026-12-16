package factory

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	storagedomain "github.com/lcmps/retroxide/domain/storage"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

func TestPrepareStorageMovesLegacyPathsToKeys(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	root := filepath.Join(directory, "storage")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)

	// An earlier version stored absolute paths in one flat folder. The image is shared by two
	// columns, and one ROM's file has gone missing.
	romAddress, imageAddress, missingAddress := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, address := range []string{romAddress, imageAddress} {
		if err := os.WriteFile(filepath.Join(root, address), []byte(address[:1]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".staged.123.tmp"), []byte("abandoned"), 0o600); err != nil {
		t.Fatal(err)
	}
	hash, _ := romdomain.NewROMHash(strings.Repeat("1", 64), strings.Repeat("2", 40), strings.Repeat("3", 32), "deadbeef")
	image := filepath.Join(root, imageAddress)
	for _, row := range []struct{ id, address string }{{"present", romAddress}, {"missing", missingAddress}} {
		file := romdomain.ROMFile{ID: "rf-" + row.id, Hash: hash, Size: 1, StoragePath: filepath.Join(root, row.address)}
		file.Hash.SHA256 = strings.Repeat(row.address[:1], 64)
		if _, err := repositories.UpsertROMFile(ctx, file); err != nil {
			t.Fatal(err)
		}
		if err := repositories.SaveROM(ctx, romdomain.ROM{ID: row.id, ROMFileID: file.ID, UploaderID: "u", Identity: romdomain.ROMIdentity{
			Title: row.id, Platform: "snes", IdentifiedBy: "test", CoverArtPath: &image, ScreenshotPath: &image,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(root, ".staged.123.tmp")
	if err := os.Chtimes(stale, timeAgo(t, staleStagedAge*2), timeAgo(t, staleStagedAge*2)); err != nil {
		t.Fatal(err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	files := storage.NewPool(root, repositories, logger)
	for range 2 { // a second start finds nothing left to do
		if err := prepareStorage(ctx, logger, repositories, files); err != nil {
			t.Fatal(err)
		}
	}

	present, err := repositories.FindROMByID(ctx, "present")
	if err != nil || present == nil {
		t.Fatal(err)
	}
	imageKey := "bb/" + imageAddress
	if *present.Identity.CoverArtPath != imageKey || *present.Identity.ScreenshotPath != imageKey {
		t.Fatalf("image paths = %s, %s; want %s", *present.Identity.CoverArtPath, *present.Identity.ScreenshotPath, imageKey)
	}
	romFile, err := repositories.FindROMFileByID(ctx, "rf-present")
	if err != nil || romFile.StoragePath != "aa/"+romAddress {
		t.Fatalf("rom file path = %+v, %v", romFile, err)
	}
	if content, err := files.Read(ctx, romFile.StoragePath); err != nil || string(content) != "a" {
		t.Fatalf("relocated rom = %q, %v", content, err)
	}
	if missing, _ := repositories.FindROMFileByID(ctx, "rf-missing"); missing.StoragePath != filepath.Join(root, missingAddress) {
		t.Fatalf("missing file's path changed to %s", missing.StoragePath)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("abandoned upload kept")
	}
	if left, _ := repositories.ListLegacyStoragePaths(ctx); len(left) != 1 {
		t.Fatalf("legacy paths left = %v, want only the missing file", left)
	}
}

func timeAgo(t *testing.T, age time.Duration) time.Time {
	t.Helper()
	return time.Now().Add(-age)
}

func TestRemoveUnreferencedFilesKeepsReferencedAndRecentFiles(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.NewPool(filepath.Join(directory, "storage"), repositories, nil)
	write := func(fill string, age time.Duration) string {
		key, err := files.Write(ctx, strings.Repeat(fill, 64), []byte(fill))
		if err != nil {
			t.Fatal(err)
		}
		modified := time.Now().Add(-age)
		if err := os.Chtimes(filepath.Join(directory, "storage", filepath.FromSlash(key)), modified, modified); err != nil {
			t.Fatal(err)
		}
		return key
	}
	romKey, thumbKey := write("a", 2*time.Hour), write("b", 2*time.Hour)
	oldOrphan, newOrphan := write("c", 2*time.Hour), write("d", time.Minute)
	hash, _ := romdomain.NewROMHash(strings.Repeat("a", 64), strings.Repeat("2", 40), strings.Repeat("3", 32), "deadbeef")
	if _, err := repositories.UpsertROMFile(ctx, romdomain.ROMFile{ID: "rf", Hash: hash, Size: 1, StoragePath: romKey}); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SaveROM(ctx, romdomain.ROM{ID: "rom", ROMFileID: "rf", UploaderID: "u", Identity: romdomain.ROMIdentity{
		Title: "t", Platform: "snes", IdentifiedBy: "test", CoverThumbPath: &thumbKey,
	}}); err != nil {
		t.Fatal(err)
	}
	// An upload in progress is not a stored key and is never touched.
	inProgress := filepath.Join(directory, "storage", ".staged.1.tmp")
	if err := os.WriteFile(inProgress, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	removed, err := removeUnreferencedFiles(ctx, repositories, files, time.Now().Add(-unreferencedGrace))
	if err != nil || removed != 1 {
		t.Fatalf("removeUnreferencedFiles() = %d, %v; want 1", removed, err)
	}
	for key, want := range map[string]bool{romKey: true, thumbKey: true, oldOrphan: false, newOrphan: true} {
		if _, err := files.Read(ctx, key); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", key, err == nil, want)
		}
	}
	if _, err := os.Stat(inProgress); err != nil {
		t.Fatal("an upload in progress was removed")
	}
}

// TestOfflineVolumeIsNotSwept: files on a volume that cannot be reached are neither removed as
// unreferenced nor counted as missing; deletions queued meanwhile run once it is back, and a
// second copy of a file kept on another volume is dropped.
func TestOfflineVolumeIsNotSwept(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	mainRoot, shareRoot := filepath.Join(directory, "storage"), filepath.Join(directory, "share")
	if err := os.MkdirAll(shareRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteMarker(shareRoot, "vol_share"); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// The main volume keeps everything free, so new files go to the share.
	if err := repositories.SaveVolumes(ctx,
		storagedomain.Volume{ID: storagedomain.MainVolumeID, Name: "Main", State: storagedomain.StateActive, Reserve: 1 << 62, CreatedAt: now, UpdatedAt: now},
		storagedomain.Volume{ID: "vol_share", Name: "NAS", Path: shareRoot, Position: 1, State: storagedomain.StateActive, CreatedAt: now, UpdatedAt: now},
	); err != nil {
		t.Fatal(err)
	}
	pool := storage.NewPool(mainRoot, repositories, nil)
	if err := pool.Load(ctx); err != nil {
		t.Fatal(err)
	}
	age := func(root, key string) {
		modified := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(filepath.Join(root, filepath.FromSlash(key)), modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	kept, err := pool.Write(ctx, strings.Repeat("a", 64), []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := pool.Write(ctx, strings.Repeat("b", 64), []byte("b"))
	if err != nil {
		t.Fatal(err)
	}
	doomed, err := pool.Write(ctx, strings.Repeat("c", 64), []byte("c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{kept, orphan, doomed} {
		age(shareRoot, key)
	}
	hash, _ := romdomain.NewROMHash(strings.Repeat("a", 64), strings.Repeat("2", 40), strings.Repeat("3", 32), "deadbeef")
	if _, err := repositories.UpsertROMFile(ctx, romdomain.ROMFile{ID: "rf", Hash: hash, Size: 1, StoragePath: kept}); err != nil {
		t.Fatal(err)
	}
	// A second copy of the kept file on the main volume, as a crash mid-move leaves.
	if _, err := storage.New(mainRoot).Write(ctx, strings.Repeat("a", 64), []byte("a")); err != nil {
		t.Fatal(err)
	}
	age(mainRoot, kept)

	// The share comes unmounted.
	marker := filepath.Join(shareRoot, storage.MarkerName)
	if err := os.Rename(marker, marker+".away"); err != nil {
		t.Fatal(err)
	}
	pool.CheckHealth(ctx)
	if err := pool.Delete(ctx, doomed); err != nil {
		t.Fatal(err)
	}
	removed, err := removeUnreferencedFiles(ctx, repositories, pool, time.Now().Add(-unreferencedGrace))
	if err != nil {
		t.Fatal(err)
	}
	// Only the main volume was walked; its copy of the kept file is the recorded copy's twin,
	// but the recorded copy cannot be read, so it stays.
	if removed != 0 {
		t.Fatalf("removed %d files while the share was offline, want 0", removed)
	}
	for _, key := range []string{kept, orphan, doomed} {
		if _, err := os.Stat(filepath.Join(shareRoot, filepath.FromSlash(key))); err != nil {
			t.Fatalf("%s left the offline share: %v", key, err)
		}
	}
	if _, err := os.Stat(filepath.Join(mainRoot, filepath.FromSlash(kept))); err != nil {
		t.Fatal("the only readable copy was removed")
	}

	// Mounted again.
	if err := os.Rename(marker+".away", marker); err != nil {
		t.Fatal(err)
	}
	pool.CheckHealth(ctx)
	if deleted, err := deletePendingFiles(ctx, repositories, pool); err != nil || deleted != 1 {
		t.Fatalf("deletePendingFiles() = %d, %v; want 1", deleted, err)
	}
	removed, err = removeUnreferencedFiles(ctx, repositories, pool, time.Now().Add(-unreferencedGrace))
	if err != nil || removed != 2 {
		t.Fatalf("removeUnreferencedFiles() = %d, %v; want the orphan and the second copy", removed, err)
	}
	if _, err := os.Stat(filepath.Join(shareRoot, filepath.FromSlash(kept))); err != nil {
		t.Fatal("the recorded copy was removed")
	}
	for root, key := range map[string]string{mainRoot: kept} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(key))); !os.IsNotExist(err) {
			t.Fatal("the second copy on the main volume was kept")
		}
	}
	for _, key := range []string{orphan, doomed} {
		if _, err := os.Stat(filepath.Join(shareRoot, filepath.FromSlash(key))); !os.IsNotExist(err) {
			t.Fatalf("%s should be gone", key)
		}
	}
	if content, err := pool.Read(ctx, kept); err != nil || string(content) != "a" {
		t.Fatalf("Read(kept) = %q, %v", content, err)
	}
}

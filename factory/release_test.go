package factory

import (
	"context"
	"testing"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// What a compression replaces is deleted at once, not left for the sweep; the sheet, which
// downloads still use, is kept.
func TestCompressingFreesTheReplacedFilesAtOnce(t *testing.T) {
	ctx := context.Background()
	for name, store := range map[string]func(*testing.T, *persistence.Repositories, *storage.Filesystem) romdomain.ROMFile{
		"tracks": nil,
		"iso": func(t *testing.T, repositories *persistence.Repositories, files *storage.Filesystem) romdomain.ROMFile {
			return storeISO(t, repositories, files, bigISO(), "ps2")
		},
		"weak chd": nil,
	} {
		t.Run(name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, discimage.NewCompressor())
			var before romdomain.ROMFile
			switch name {
			case "tracks":
				sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
				assembled, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
				if err != nil {
					t.Fatal(err)
				}
				before = findFile(t, repositories, assembled.ID)
			case "iso":
				before = store(t, repositories, files)
				if err := service.Index(ctx, before, "disc"); err != nil {
					t.Fatal(err)
				}
				before = findFile(t, repositories, before.ID)
			default:
				before = indexCHD(t, service, repositories, files, weakCHD(t, bigISO(), "", "zstd"))
			}
			replaced := []string{before.StoragePath}
			tracks, err := repositories.FindDiscTracks(ctx, before.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, track := range tracks {
				if track.StoragePath != nil {
					replaced = append(replaced, *track.StoragePath)
				}
			}
			if err := service.RequestCompression(ctx, before); err != nil {
				t.Fatal(err)
			}
			if done, err := service.CompressPending(ctx); done != 1 || err != nil {
				t.Fatalf("compressed %d, %v", done, err)
			}
			after := findFile(t, repositories, before.ID)
			for _, path := range replaced {
				if _, err := files.Read(ctx, path); err == nil && path != after.StoragePath && (before.SheetPath == nil || path != *before.SheetPath) {
					t.Errorf("%s was kept", path)
				}
			}
			if _, err := files.Read(ctx, after.StoragePath); err != nil {
				t.Fatalf("the CHD is missing: %v", err)
			}
			if after.SheetPath != nil {
				if _, err := files.Read(ctx, *after.SheetPath); err != nil {
					t.Fatalf("the sheet was deleted: %v", err)
				}
			}
		})
	}
}

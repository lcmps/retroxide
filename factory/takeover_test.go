package factory

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
)

// A CHD uploaded of a disc kept as tracks takes their place: the disc keeps its record, ROMs and
// downloads, and only the smaller copy stays.
func TestAnUploadedCHDReplacesTheDiscsTracks(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	assembled, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	before := findFile(t, repositories, assembled.ID)
	var archive bytes.Buffer
	if err := service.Archive(ctx, before, "Game", &archive); err != nil {
		t.Fatal(err)
	}
	trackFiles := storedTrackPaths(t, repositories, before.ID)

	upload := storeFile(t, repositories, files, chdFixture(t, "cd-cdlz.chd"))
	err = service.Index(ctx, upload, "disc")
	if !fault.IsCode(err, fault.CodeROMAlreadyExists) || !errors.Is(err, discs.ErrKeptAsUpload) {
		t.Fatalf("Index() = %v, want a duplicate now kept as the upload", err)
	}
	after := findFile(t, repositories, before.ID)
	if after.Format != romdomain.FormatCHD || after.StoragePath != upload.StoragePath || after.Hash != upload.Hash ||
		*after.DiscIdentity != *before.DiscIdentity || after.CHDCheck != romdomain.CHDCheckOK {
		t.Fatalf("after = %+v", after)
	}
	if gone, _ := repositories.FindROMFileByID(ctx, upload.ID); gone != nil {
		t.Error("the upload's own record was kept")
	}
	for _, path := range trackFiles {
		if _, err := files.Read(ctx, path); err == nil {
			t.Errorf("track file %s was kept", path)
		}
	}
	if len(storedTrackPaths(t, repositories, before.ID)) != 0 {
		t.Error("tracks still point at their files")
	}
	var again bytes.Buffer
	if err := service.Archive(ctx, after, "Game", &again); err != nil || !bytes.Equal(zipEntries(t, again.Bytes()), zipEntries(t, archive.Bytes())) {
		t.Fatalf("the disc downloads differently: %v", err)
	}
}

// An ISO kept as uploaded gives way to its CHD, which then downloads the same ISO.
func TestAnUploadedCHDReplacesTheISO(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	image := bigISO()
	iso := storeISO(t, repositories, files, image, "ps2")
	if err := service.Index(ctx, iso, "disc"); err != nil {
		t.Fatal(err)
	}
	upload := storeFile(t, repositories, files, weakCHD(t, image, "", "lzma"))
	if err := service.Index(ctx, upload, "disc"); !errors.Is(err, discs.ErrKeptAsUpload) {
		t.Fatalf("Index() = %v", err)
	}
	after := findFile(t, repositories, iso.ID)
	if after.Format != romdomain.FormatDVD || after.DiscIdentity == nil || after.StoragePath != upload.StoragePath {
		t.Fatalf("after = %+v", after)
	}
	if _, err := files.Read(ctx, iso.StoragePath); err == nil {
		t.Error("the ISO was kept")
	}
	var out bytes.Buffer
	if err := service.ISO(ctx, after, &out); err != nil || !bytes.Equal(out.Bytes(), image) {
		t.Fatalf("the ISO downloads differently: %v", err)
	}
	// The ISO uploaded again is now the disc the library holds.
	again := storeFileAt(t, repositories, files, image, "")
	again.ID = "rf_" + again.Hash.SHA256
	if _, err := repositories.UpsertROMFile(ctx, again); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Fatalf("the ISO again = %v, want it already in the library", err)
	}
}

// A CHD that fails its own check replaces nothing, and a CHD never replaces another one.
func TestOnlyAGoodSmallerCHDReplacesACopy(t *testing.T) {
	ctx := context.Background()
	for name, content := range map[string][]byte{
		"wrong hash":  damageHash(chdFixture(t, "cd-cdlz.chd")),
		"another chd": weakCHD(t, rawTrack(bigISO()), rawSheet, "none"),
	} {
		t.Run(name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, discimage.NewCompressor())
			var before romdomain.ROMFile
			if name == "wrong hash" {
				sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
				assembled, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
				if err != nil {
					t.Fatal(err)
				}
				before = findFile(t, repositories, assembled.ID)
			} else {
				before = indexCHD(t, service, repositories, files, weakCHD(t, rawTrack(bigISO()), rawSheet, "cdlz"))
			}
			err := service.Index(ctx, storeFile(t, repositories, files, content), "disc")
			if !fault.IsCode(err, fault.CodeROMAlreadyExists) || errors.Is(err, discs.ErrKeptAsUpload) {
				t.Fatalf("Index() = %v", err)
			}
			if after := findFile(t, repositories, before.ID); after.StoragePath != before.StoragePath || after.Format != before.Format {
				t.Fatalf("after = %+v", after)
			}
		})
	}
}

func storedTrackPaths(t *testing.T, repositories interface {
	FindDiscTracks(context.Context, string) ([]romdomain.DiscTrack, error)
}, id string) []string {
	t.Helper()
	tracks, err := repositories.FindDiscTracks(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, track := range tracks {
		if track.StoragePath != nil {
			paths = append(paths, *track.StoragePath)
		}
	}
	return slices.Compact(paths)
}

// zipEntries is every entry of a zip, name and content, in order.
func zipEntries(t *testing.T, archive []byte) []byte {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var all []byte
	for _, entry := range reader.File {
		content, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(content)
		content.Close()
		if err != nil {
			t.Fatal(err)
		}
		all = append(append(append(all, entry.Name...), 0), data...)
	}
	return all
}

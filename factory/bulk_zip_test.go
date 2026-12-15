package factory

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"strings"
	"testing"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func titlesOf(titles ...romdomain.ArchiveTitle) iter.Seq2[romdomain.ArchiveTitle, error] {
	return func(yield func(romdomain.ArchiveTitle, error) bool) {
		for _, title := range titles {
			if !yield(title, nil) {
				return
			}
		}
	}
}

// Titles go in their platform's folder, same names are numbered rather than overwritten, a title
// that tries to leave its folder cannot, and every file comes out as stored.
func TestBulkZipNames(t *testing.T) {
	service, archived, want := threeDiscs(t, gameDisc)
	tracks, chd, iso := archived[0], archived[1], archived[2]
	single := func(disc romdomain.ArchiveDisc) []romdomain.ArchiveDisc { return []romdomain.ArchiveDisc{disc} }
	var out bytes.Buffer
	err := service.ArchiveTitles(context.Background(), titlesOf(
		romdomain.ArchiveTitle{Folder: "PlayStation", Name: "Game", Discs: archived},
		romdomain.ArchiveTitle{Folder: "PlayStation", Name: "game", Discs: single(chd)},
		romdomain.ArchiveTitle{Folder: "PlayStation", Name: "Tracks", Discs: single(tracks)},
		romdomain.ArchiveTitle{Folder: "..", Name: "../../etc/passwd", Discs: single(iso)},
		romdomain.ArchiveTitle{Folder: "PlayStation", Name: "Empty"},
	), func() (string, string) { return "SKIPPED.txt", "rom-x\tnot found\n" }, &out)
	if err != nil {
		t.Fatal(err)
	}
	keepZip(t, "bulk", out.Bytes())
	reader := openZip(t, out.Bytes())
	var names []string
	for _, file := range reader.File {
		names = append(names, file.Name)
		if !safeEntryName(file.Name) {
			t.Errorf("unsafe entry name %q", file.Name)
		}
	}
	wantNames := strings.Join([]string{
		"PlayStation/Game/Game (Disc 1)/Game (Disc 1).cue",
		"PlayStation/Game/Game (Disc 1)/track01.bin",
		"PlayStation/Game/Game (Disc 2).chd",
		"PlayStation/Game/Game (Disc 3).iso",
		"PlayStation/Game/Game.m3u",
		// Case is ignored, as on Windows and macOS.
		"PlayStation/game (2).chd",
		"PlayStation/Tracks/Tracks.cue",
		"PlayStation/Tracks/track01.bin",
		"Other/.. .. etc passwd.iso",
		"SKIPPED.txt",
	}, "|")
	if got := strings.Join(names, "|"); got != wantNames {
		t.Fatalf("entries =\n%s\nwant\n%s", strings.ReplaceAll(got, "|", "\n"), strings.ReplaceAll(wantNames, "|", "\n"))
	}
	stored := map[string]string{
		"PlayStation/Game/Game (Disc 1)/track01.bin": want["Game (Disc 1)/track01.bin"],
		"PlayStation/Game/Game (Disc 2).chd":         want["Game (Disc 2).chd"],
		"PlayStation/game (2).chd":                   want["Game (Disc 2).chd"],
		"PlayStation/Tracks/track01.bin":             want["Game (Disc 1)/track01.bin"],
		"Other/.. .. etc passwd.iso":                 want["Game (Disc 3).iso"],
	}
	for _, file := range reader.File {
		if expected, ok := stored[file.Name]; ok && sha1Hex(zipEntry(t, file)) != expected {
			t.Errorf("%s differs from what was stored", file.Name)
		}
		if file.Name == "PlayStation/Game/Game.m3u" {
			if got := string(zipEntry(t, file)); got != "Game (Disc 1)/Game (Disc 1).cue\nGame (Disc 2).chd\nGame (Disc 3).iso\n" {
				t.Errorf("playlist = %q", got)
			}
		}
	}
}

// A title that cannot be read ends the zip with an error, so the download fails rather than
// looking complete.
func TestBulkZipStopsOnAnError(t *testing.T) {
	service, archived, _ := threeDiscs(t, gameDisc)
	failing := func(yield func(romdomain.ArchiveTitle, error) bool) {
		if yield(romdomain.ArchiveTitle{Folder: "PlayStation", Name: "Game", Discs: archived}, nil) {
			yield(romdomain.ArchiveTitle{}, errors.New("database is gone"))
		}
	}
	if err := service.ArchiveTitles(context.Background(), failing, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("no error")
	}
}

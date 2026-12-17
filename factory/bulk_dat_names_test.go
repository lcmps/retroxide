package factory

import (
	"context"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/rom"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestBulkDATNames(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil)
	entry := func(name string, content []byte) []datdomain.Entry {
		sha, crc := sum(content)
		return []datdomain.Entry{{Name: name, Size: int64(len(content)), SHA1: sha, CRC32: crc}}
	}
	quest, racer := []byte("Pocket Quest cartridge"), []byte("Racer cartridge")
	activateDAT(t, repositories, "gb", datdomain.TracksAll,
		datGame{"Pocket Quest (USA, Europe) (Rev 1)", entry("Pocket Quest (USA, Europe) (Rev 1).gb", quest)},
		datGame{"Racer (Japan)", entry("Racer (Japan).gb", racer)},
	)
	brazil := "Brazil"
	add := func(id, owner string, content []byte, region *string) {
		file := storeFile(t, repositories, files, content)
		if err := repositories.SaveROM(ctx, romdomain.ROM{ID: id, ROMFileID: file.ID, UploaderID: owner, Identity: romdomain.ROMIdentity{
			Title: "my " + id, Platform: "gb", Region: region, IdentifiedBy: "hasheous", Confidence: 95,
		}}); err != nil {
			t.Fatal(err)
		}
		if err := verifier.Verify(ctx, file.ID); err != nil {
			t.Fatal(err)
		}
	}
	add("quest", "usr_a", quest, nil)
	add("racer", "usr_a", racer, &brazil)
	add("homebrew", "usr_a", []byte("nobody listed this"), nil)
	add("theirs", "usr_b", []byte("someone else's"), nil)

	service := rom.NewService(repositories, files, nil, nil).WithVerifications(repositories)
	bulk := rom.NewBulkService(service, repositories)
	selection := rom.Selection{ROMIDs: []string{"quest", "racer", "homebrew", "theirs"}}
	preview, err := bulk.Preview(ctx, memberA, selection)
	if err != nil || preview.ROMs != 3 || preview.DATNames != 2 || preview.Skipped != 1 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	result, err := bulk.ApplyDATNames(ctx, memberA, selection)
	if err != nil {
		t.Fatal(err)
	}
	skipped := map[string]string{}
	for _, skip := range result.Skipped {
		skipped[skip.ID] = skip.Code
	}
	if result.Done != 2 || skipped["homebrew"] != rom.SkipNotVerified || skipped["theirs"] != rom.SkipNotFound {
		t.Fatalf("result = %+v", result)
	}
	if got := findROM(t, repositories, "quest"); got.Title != "Pocket Quest" || got.Region == nil || *got.Region != "USA, Europe" ||
		got.Version == nil || *got.Version != "Rev 1" || got.IdentifiedBy != romdomain.IdentifiedByDAT {
		t.Fatalf("quest = %+v", got)
	}
	// A region someone set is kept.
	if got := findROM(t, repositories, "racer"); got.Title != "Racer" || got.Region == nil || *got.Region != "Brazil" {
		t.Fatalf("racer = %+v", got)
	}
	if got := findROM(t, repositories, "homebrew"); got.Title != "my homebrew" {
		t.Fatalf("homebrew = %+v", got)
	}

	// Again: nothing left to rename.
	result, err = bulk.ApplyDATNames(ctx, memberA, rom.Selection{ROMIDs: []string{"quest"}})
	if err != nil || result.Done != 0 || len(result.Skipped) != 1 || result.Skipped[0].Code != rom.SkipAlreadyNamed {
		t.Fatalf("again = %+v, %v", result, err)
	}
}

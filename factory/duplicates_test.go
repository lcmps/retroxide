package factory

import (
	"bytes"
	"context"
	"testing"

	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

// saveROM gives a file a ROM of its own, as another user's upload would.
func saveROM(t *testing.T, repositories *persistence.Repositories, id, fileID, owner, title string) {
	t.Helper()
	if err := repositories.SaveROM(context.Background(), romdomain.ROM{ID: id, ROMFileID: fileID, UploaderID: owner,
		Identity: romdomain.ROMIdentity{Title: title, Platform: "ps2", IdentifiedBy: "test"}}); err != nil {
		t.Fatal(err)
	}
}

// Discs stored twice before an uploaded CHD replaced its copy, or before discs had identities,
// are found and merged onto the checked CHD, each ROM keeping its own title and owner.
func TestDiscsStoredTwiceAreMergedOntoTheirCHD(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)

	// An ISO and its CHD, stored as earlier versions kept them.
	image := bigISO()
	isoCHD := indexCHD(t, service, repositories, files, weakCHD(t, image, "", "lzma"))
	iso := storeFile(t, repositories, files, image)
	if err := repositories.DB.Exec("UPDATE rom_file SET format = ? WHERE id = ?", string(romdomain.FormatFile), iso.ID).Error; err != nil {
		t.Fatal(err)
	}
	iso = findFile(t, repositories, iso.ID)
	saveROM(t, repositories, "rom-iso-chd", isoCHD.ID, "alice", "Racer (CHD)")
	saveROM(t, repositories, "rom-iso", iso.ID, "bob", "Racer (ISO)")

	// A disc kept as tracks, and the same disc as a CHD indexed without an identity.
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	assembled, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	trackDisc := findFile(t, repositories, assembled.ID)
	tracks, err := repositories.FindDiscTracks(ctx, trackDisc.ID)
	if err != nil {
		t.Fatal(err)
	}
	for index := range tracks {
		tracks[index].StoragePath = nil
	}
	cd := storeFile(t, repositories, files, chdFixture(t, "cd-cdlz.chd"))
	if err := repositories.SaveDisc(ctx, cd.ID, romdomain.FormatCHD, nil, tracks); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCHDCheck(ctx, cd.ID, romdomain.CHDCheckOK); err != nil {
		t.Fatal(err)
	}
	saveROM(t, repositories, "rom-tracks", trackDisc.ID, "alice", "Game (tracks)")
	saveROM(t, repositories, "rom-cd", cd.ID, "bob", "Game (CHD)")
	trackFiles := storedTrackPaths(t, repositories, trackDisc.ID)

	found, err := service.DuplicateDiscs(ctx)
	if err != nil || len(found) != 2 {
		t.Fatalf("DuplicateDiscs() = %+v, %v", found, err)
	}
	kept := map[string]string{}
	for _, duplicate := range found {
		if !duplicate.Mergeable || len(duplicate.KeepTitles) != 1 || len(duplicate.DropTitles) != 1 {
			t.Errorf("duplicate = %+v", duplicate)
		}
		kept[duplicate.Drop.ID] = duplicate.Keep.ID
	}
	if kept[iso.ID] != isoCHD.ID || kept[trackDisc.ID] != cd.ID {
		t.Fatalf("kept = %v, want each CHD", kept)
	}

	merged, freed, err := service.MergeDuplicateDiscs(ctx)
	if err != nil || merged != 2 || freed != iso.Size+trackDisc.Size {
		t.Fatalf("MergeDuplicateDiscs() = %d, %d, %v", merged, freed, err)
	}
	for romID, want := range map[string]string{"rom-iso": isoCHD.ID, "rom-iso-chd": isoCHD.ID, "rom-tracks": cd.ID, "rom-cd": cd.ID} {
		rom, err := repositories.FindROMByID(ctx, romID)
		if err != nil || rom == nil || rom.ROMFileID != want {
			t.Errorf("%s = %+v, %v; want file %s", romID, rom, err, want)
		}
		discs, err := repositories.FindROMDiscs(ctx, romID)
		if err != nil || len(discs) != 1 || discs[0].ROMFileID != want {
			t.Errorf("%s discs = %+v, %v", romID, discs, err)
		}
	}
	if rom, _ := repositories.FindROMByID(ctx, "rom-iso"); rom.Identity.Title != "Racer (ISO)" || rom.UploaderID != "bob" {
		t.Errorf("the ROM changed: %+v", rom)
	}
	for _, id := range []string{iso.ID, trackDisc.ID} {
		if gone, _ := repositories.FindROMFileByID(ctx, id); gone != nil {
			t.Errorf("file %s was kept", id)
		}
	}
	for _, path := range append(trackFiles, iso.StoragePath) {
		if _, err := files.Read(ctx, path); err == nil {
			t.Errorf("%s was kept on disk", path)
		}
	}
	if identity := findFile(t, repositories, cd.ID).DiscIdentity; identity == nil || *identity != *trackDisc.DiscIdentity {
		t.Errorf("the CHD did not take the disc's identity: %v", identity)
	}
	var out bytes.Buffer
	if err := service.ISO(ctx, findFile(t, repositories, isoCHD.ID), &out); err != nil || !bytes.Equal(out.Bytes(), image) {
		t.Fatalf("the ISO downloads differently: %v", err)
	}
	if found, err := service.DuplicateDiscs(ctx); err != nil || len(found) != 0 {
		t.Fatalf("left = %+v, %v", found, err)
	}
}

// A ROM that uses both copies, as two of its discs, is left as it is.
func TestADiscStoredTwiceInOneROMIsNotMerged(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	image := bigISO()
	chd := indexCHD(t, service, repositories, files, weakCHD(t, image, "", "lzma"))
	iso := storeFile(t, repositories, files, image)
	if err := repositories.DB.Exec("UPDATE rom_file SET format = ? WHERE id = ?", string(romdomain.FormatFile), iso.ID).Error; err != nil {
		t.Fatal(err)
	}
	saveROM(t, repositories, "rom-both", chd.ID, "alice", "Racer")
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: "rom-both", ROMFileID: iso.ID, Number: 2}); err != nil {
		t.Fatal(err)
	}
	found, err := service.DuplicateDiscs(ctx)
	if err != nil || len(found) != 1 || found[0].Mergeable {
		t.Fatalf("DuplicateDiscs() = %+v, %v", found, err)
	}
	if merged, _, err := service.MergeDuplicateDiscs(ctx); err != nil || merged != 0 {
		t.Fatalf("merged %d, %v", merged, err)
	}
	if _, err := files.Read(ctx, iso.StoragePath); err != nil {
		t.Fatal("the ISO was deleted")
	}
}

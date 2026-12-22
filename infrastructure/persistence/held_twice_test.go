package persistence

import (
	"strings"
	"testing"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	uploadsdomain "github.com/lcmps/retroxide/domain/uploads"
)

// heldTwice keeps the discs stored twice that this run seeded, as a shared MySQL database may
// hold others.
func heldTwice(d *discDeletion) []romdomain.HeldTwice {
	d.t.Helper()
	all, err := d.repositories.ListDiscsHeldTwice(d.ctx)
	if err != nil {
		d.t.Fatal(err)
	}
	var mine []romdomain.HeldTwice
	for _, pair := range all {
		if strings.HasPrefix(pair.Files[0].ID, d.prefix) {
			mine = append(mine, pair)
		}
	}
	return mine
}

// track is a disc's only track, with the hashes and size of file.
func onlyTrack(file romdomain.ROMFile) []romdomain.DiscTrack {
	return []romdomain.DiscTrack{{Number: 1, Mode: "MODE1/2048", SectorBytes: 2048, Frames: 1, Size: int64(file.Size), Hash: file.Hash, Filename: "disc.iso"}}
}

// The queries that find, merge and replace discs stored twice, on SQLite and, with
// RETROXIDE_TEST_MYSQL_URL set, on MySQL.
func TestDiscsStoredTwiceInTheDatabase(t *testing.T) {
	d := openDiscDeletion(t)
	iso := validROMFile(d.id("iso"), "an iso")
	iso.Format = romdomain.FormatFile
	iso.StoragePath = "ab/" + iso.Hash.SHA256
	chd := validROMFile(d.id("chd"), "its chd")
	chd.StoragePath = "cd/" + chd.Hash.SHA256
	for _, file := range []romdomain.ROMFile{iso, chd} {
		if _, err := d.repositories.UpsertROMFile(d.ctx, file); err != nil {
			t.Fatal(err)
		}
	}
	identity := romdomain.DiscIdentity(onlyTrack(iso))
	if err := d.repositories.SaveDisc(d.ctx, chd.ID, romdomain.FormatDVD, &identity, onlyTrack(iso)); err != nil {
		t.Fatal(err)
	}
	for owner, file := range map[string]string{"alice": chd.ID, "bob": iso.ID} {
		game := romdomain.ROM{ID: d.id("rom-" + owner), ROMFileID: file, UploaderID: owner,
			Identity: romdomain.ROMIdentity{Title: "Racer " + owner, Platform: "ps2", IdentifiedBy: "test"}}
		if err := d.repositories.SaveROM(d.ctx, game); err != nil {
			t.Fatal(err)
		}
	}

	found := heldTwice(d)
	if len(found) != 1 || found[0].Files[0].ID != chd.ID || found[0].Files[1].ID != iso.ID || found[0].Shared ||
		len(found[0].Titles[0]) != 1 || found[0].Titles[1][0] != "Racer bob" {
		t.Fatalf("ListDiscsHeldTwice() = %+v", found)
	}
	paths, err := d.repositories.MergeDiscFiles(d.ctx, chd.ID, iso.ID)
	if err != nil || len(paths) == 0 || paths[0] != iso.StoragePath {
		t.Fatalf("MergeDiscFiles() = %v, %v", paths, err)
	}
	for _, owner := range []string{"alice", "bob"} {
		if game, err := d.repositories.FindROMByID(d.ctx, d.id("rom-"+owner)); err != nil || game == nil || game.ROMFileID != chd.ID {
			t.Errorf("%s's ROM = %+v, %v", owner, game, err)
		}
	}
	if gone, _ := d.repositories.FindROMFileByID(d.ctx, iso.ID); gone != nil {
		t.Error("the merged copy was kept")
	}
	if left := heldTwice(d); len(left) != 0 {
		t.Fatalf("left = %+v", left)
	}
	if _, err := d.repositories.MergeDiscFiles(d.ctx, chd.ID, iso.ID); !fault.IsCode(err, fault.CodeNotFound) {
		t.Fatalf("merging again = %v, want not found", err)
	}

	// A smaller copy of the disc takes the CHD's place, keeping its record and ROMs.
	smaller := validROMFile(d.id("smaller"), "smaller")
	smaller.StoragePath = "ef/" + smaller.Hash.SHA256
	if _, err := d.repositories.UpsertROMFile(d.ctx, smaller); err != nil {
		t.Fatal(err)
	}
	if held, err := d.repositories.FindROMFileByID(d.ctx, smaller.ID); held == nil || err != nil {
		t.Fatalf("smaller = %v, %v", held, err)
	}
	if held, err := d.repositories.FindROMFileByID(d.ctx, chd.ID); held == nil || err != nil {
		t.Fatalf("chd = %v, %v", held, err)
	}
	if err := d.repositories.AdoptDiscFile(d.ctx, chd.ID, smaller.ID, romdomain.FormatDVD, nil, nil); err != nil {
		t.Fatal(err)
	}
	if kept, err := d.repositories.FindROMFileByID(d.ctx, chd.ID); err != nil || kept == nil || kept.Hash.SHA256 != smaller.Hash.SHA256 || kept.StoragePath != smaller.StoragePath {
		t.Fatalf("after adopting, the file = %+v, %v", kept, err)
	}
	if gone, _ := d.repositories.FindROMFileByID(d.ctx, smaller.ID); gone != nil {
		t.Error("the adopted file kept its own record")
	}

	// An upload that became no ROM has none to find.
	upload := uploadsdomain.Upload{ID: d.id("upl"), UploaderID: "bob", OriginalFilename: "Racer.chd", Status: uploadsdomain.UploadStatusProcessing}
	if err := d.repositories.SaveUpload(d.ctx, upload); err != nil {
		t.Fatal(err)
	}
	upload.Status = uploadsdomain.UploadStatusFailed
	if err := d.repositories.SaveUpload(d.ctx, upload); err != nil {
		t.Fatal(err)
	}
	if romID, err := d.repositories.FindROMIDByUploadID(d.ctx, upload.ID); err != nil || romID != nil {
		t.Fatalf("FindROMIDByUploadID() = %v, %v", romID, err)
	}
}

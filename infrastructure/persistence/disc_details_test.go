package persistence

import (
	"context"
	"slices"
	"testing"
	"time"

	"errors"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/fault"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestDiscDetails(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseDiscDetails(t, ctx, repositories, "t")
}

// exerciseDiscDetails covers what is recorded about a disc beyond its tracks: its serial, its
// CHD's own check, and the platform its serial moves a ROM to. prefix keeps its rows apart.
func exerciseDiscDetails(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	file, err := repositories.UpsertROMFile(ctx, validROMFile("rf-"+prefix, "disc "+prefix))
	if err != nil {
		t.Fatal(err)
	}
	romID := "rom-" + prefix
	if err := repositories.SaveROM(ctx, romdomain.ROM{
		ID: romID, ROMFileID: file.ID, UploaderID: "user-1",
		Identity: romdomain.ROMIdentity{Title: "Game", Platform: "psx", IdentifiedBy: romdomain.IdentifiedByFilename},
	}); err != nil {
		t.Fatal(err)
	}
	verifiable := func() *appdat.VerifiableFile {
		found, err := repositories.VerifiableFile(ctx, file.ID)
		if err != nil || found == nil {
			t.Fatalf("file = %+v, %v", found, err)
		}
		return found
	}
	if got := verifiable(); got.Serial != nil {
		t.Fatalf("a serial never looked for = %+v", got.Serial)
	}
	// A disc without a serial is remembered as such; saving a check without one keeps it.
	for _, serial := range []romdomain.DiscSerial{{}, {Platform: "ps2", Serial: "SLUS-20312"}} {
		if err := repositories.SaveVerification(ctx, appdat.Verification{ROMFileID: file.ID, Status: datdomain.StatusUnknown, At: time.Now(), Serial: &serial}); err != nil {
			t.Fatal(err)
		}
		if err := repositories.SaveVerification(ctx, appdat.Verification{ROMFileID: file.ID, Status: datdomain.StatusUnknown, At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if got := verifiable(); got.Serial == nil || *got.Serial != serial {
			t.Fatalf("serial = %+v, want %+v", got.Serial, serial)
		}
	}

	for _, want := range []bool{true, false} {
		if moved, err := repositories.MoveGuessedROM(ctx, romID, "ps2"); err != nil || moved != want {
			t.Fatalf("moved = %t, %v; want %t", moved, err, want)
		}
	}
	if got := verifiable(); got.Platform != "ps2" || got.IdentifiedBy != romdomain.IdentifiedByFilename {
		t.Fatalf("moved file = %+v", got)
	}
	if err := repositories.DB.Model(&ROMModel{}).Where("id = ?", romID).Update("identified_by", romdomain.IdentifiedByManual).Error; err != nil {
		t.Fatal(err)
	}
	if moved, err := repositories.MoveGuessedROM(ctx, romID, "psp"); err != nil || moved {
		t.Fatalf("a ROM named by hand moved: %t, %v", moved, err)
	}

	if err := repositories.SaveDisc(ctx, file.ID, romdomain.FormatDVD, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCHDCheck(ctx, file.ID, romdomain.CHDCheckDamaged); err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCompressRequested(ctx, file.ID, true); err != nil {
		t.Fatal(err)
	}
	waiting, err := repositories.ListCompressionRequests(ctx, 1000)
	if err != nil || !slices.ContainsFunc(waiting, func(waiting romdomain.ROMFile) bool {
		return waiting.ID == file.ID && waiting.CHDCheck == romdomain.CHDCheckDamaged && waiting.DiscSerial == "SLUS-20312"
	}) {
		t.Fatalf("CHDs waiting to be compressed again = %+v, %v", waiting, err)
	}
	// A CHD this server made was read back whole, so it counts as checked.
	other := validROMFile("rf-x"+prefix, "recompressed "+prefix)
	if err := repositories.ReplaceROMFileContent(ctx, file.ID, other.Hash, other.Size, other.StoragePath, romdomain.FormatDVD); err != nil {
		t.Fatal(err)
	}
	if after, err := repositories.FindROMFileByID(ctx, file.ID); err != nil || after.CHDCheck != romdomain.CHDCheckOK || after.CompressRequested {
		t.Fatalf("after recompressing = %+v, %v", after, err)
	}
}

// An ISO uploaded again after its disc was compressed finds its own record, kept under the same
// ID with the CHD's hashes, and is reported as already in the library.
func TestUploadingAnISOAgainAfterItWasCompressed(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	iso := validROMFile("rf_isohash", "isohash")
	if _, err := repositories.UpsertROMFile(ctx, iso); err != nil {
		t.Fatal(err)
	}
	chd := validROMFile("unused", "chdhash")
	if err := repositories.ReplaceROMFileContent(ctx, iso.ID, chd.Hash, chd.Size, chd.StoragePath, romdomain.FormatDVD); err != nil {
		t.Fatal(err)
	}
	_, err := repositories.UpsertROMFile(ctx, iso)
	if appError, ok := errors.AsType[*fault.Error](err); !ok || appError.Code != fault.CodeROMAlreadyExists || *appError.ExistingROMFileID != iso.ID {
		t.Fatalf("UpsertROMFile() = %v, want the disc already in the library", err)
	}
}

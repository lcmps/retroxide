package factory

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"github.com/lcmps/retroxide/application/discs"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/persistence"
)

func TestRepairCHDCorrectsOnlyItsStoredHashes(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"cd-cdfl.chd", "gd.chd", "raw-zstd.chd"} {
		for offset, hash := range map[int]string{64: "content", 84: "overall"} {
			t.Run(name+" "+hash, func(t *testing.T) {
				service, repositories, files := compressionFixture(t, nil)
				good := chdFixture(t, name)
				wrong := bytes.Clone(good)
				wrong[offset] ^= 0xff
				before := indexCHD(t, service, repositories, files, wrong)
				tracks := tracksOf(t, repositories, before.ID)
				if before.CHDCheck != romdomain.CHDCheckMismatch {
					t.Fatalf("check = %q", before.CHDCheck)
				}
				if err := service.RepairCHD(ctx, before.ID); err != nil {
					t.Fatal(err)
				}
				after := findFile(t, repositories, before.ID)
				content, err := files.Read(ctx, after.StoragePath)
				if err != nil || !bytes.Equal(content, good) {
					t.Fatalf("the repaired CHD is not the original one: %v", err)
				}
				if after.CHDCheck != romdomain.CHDCheckOK || after.Format != before.Format || after.Hash == before.Hash ||
					!reflect.DeepEqual(after.DiscIdentity, before.DiscIdentity) || !reflect.DeepEqual(tracksOf(t, repositories, before.ID), tracks) {
					t.Fatalf("after = %+v, before %+v", after, before)
				}
				// A repeated job finds nothing to do.
				if err := service.RepairCHD(ctx, before.ID); err != nil || findFile(t, repositories, before.ID).StoragePath != after.StoragePath {
					t.Fatalf("again = %v", err)
				}
			})
		}
	}
}

func TestRepairCHDKeepsWhatItCannotRepair(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	damaged := chdFixture(t, "cd-cdlz.chd")
	damaged[len(damaged)/2] ^= 0xff
	before := indexCHD(t, service, repositories, files, damaged)
	if err := service.RepairCHD(ctx, before.ID); err != nil || findFile(t, repositories, before.ID).CHDCheck != romdomain.CHDCheckDamaged {
		t.Fatalf("a damaged CHD was touched: %v", err)
	}
	// Damaged since it was checked: the repair fails and can be asked for again.
	if err := repositories.SetCHDCheck(ctx, before.ID, romdomain.CHDCheckRepairing); err != nil {
		t.Fatal(err)
	}
	if err := service.RepairCHD(ctx, before.ID); err == nil {
		t.Fatal("a damaged CHD was repaired")
	}
	if after := findFile(t, repositories, before.ID); after.CHDCheck != romdomain.CHDCheckMismatch || after.StoragePath != before.StoragePath {
		t.Fatalf("after = %+v", after)
	}
}

func tracksOf(t *testing.T, repositories *persistence.Repositories, id string) []romdomain.DiscTrack {
	t.Helper()
	var repository discs.Repository = repositories
	tracks, err := repository.FindDiscTracks(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tracks
}

package factory

import (
	"context"
	"slices"
	"testing"

	"github.com/lcmps/retroxide/application/libraries"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestLibrariesPage(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	add := func(id, owner string) {
		file := storeFile(t, repositories, files, []byte("cartridge "+id))
		if err := repositories.SaveROM(ctx, romdomain.ROM{ID: id, ROMFileID: file.ID, UploaderID: owner, Identity: romdomain.ROMIdentity{
			Title: id, Platform: "gb", IdentifiedBy: "manual", Confidence: 100,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	add("alpha", "usr_a")
	add("beta", "usr_a")
	add("gamma", "usr_a")
	add("theirs", "usr_b")

	service := libraries.NewService(repositories, repositories)
	favourites, err := service.Create(ctx, memberA, "Favourites")
	if err != nil {
		t.Fatal(err)
	}
	others, err := service.Create(ctx, memberB, "Others")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha", "beta"} {
		if err := service.AddItem(ctx, memberA, favourites.LibraryID, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.AddItem(ctx, memberB, others.LibraryID, "theirs"); err != nil {
		t.Fatal(err)
	}

	listed, err := service.List(ctx, memberA)
	if err != nil || len(listed) != 1 || listed[0].ROMCount != 2 {
		t.Fatalf("List() = %+v, %v", listed, err)
	}
	if listed, err := service.List(ctx, datAdmin); err != nil || len(listed) != 2 {
		t.Fatalf("List() as admin = %+v, %v", listed, err)
	}
	if renamed, err := service.Rename(ctx, memberA, favourites.LibraryID, "RPGs"); err != nil || renamed.Name != "RPGs" || renamed.ROMCount != 2 {
		t.Fatalf("Rename() = %+v, %v", renamed, err)
	}

	// The library's listing, paged and counted like the whole library's.
	list := func(requester identity.Requester, libraryID string) []string {
		t.Helper()
		page, err := rom.NewListROMService(repositories).List(ctx, requester, rom.ListRequest{Limit: 10, Library: &libraryID})
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, item := range page.Item {
			ids = append(ids, item.ROMID)
		}
		if page.Total == nil || *page.Total != uint64(len(ids)) {
			t.Errorf("total = %v, want %d", page.Total, len(ids))
		}
		return ids
	}
	if got := list(memberA, favourites.LibraryID); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Errorf("library listing = %v", got)
	}
	if got := list(memberA, others.LibraryID); len(got) != 0 {
		t.Errorf("another person's library listed %v", got)
	}
	if got := list(datAdmin, others.LibraryID); !slices.Equal(got, []string{"theirs"}) {
		t.Errorf("an administrator's listing of it = %v", got)
	}

	// Selecting everything in the library's view selects only the library's ROMs.
	bulk := rom.NewBulkService(rom.NewService(repositories, files, nil, nil), repositories)
	ids, err := bulk.Resolve(ctx, memberA, rom.Selection{Filter: &rom.SelectionFilter{Library: &favourites.LibraryID}, Exclude: []string{"beta"}})
	if err != nil || !slices.Equal(ids, []string{"alpha"}) {
		t.Fatalf("Resolve() = %v, %v", ids, err)
	}

	// Deleting the library keeps its ROMs.
	if err := service.Delete(ctx, memberB, favourites.LibraryID); err == nil {
		t.Fatal("another user deleted the library")
	}
	if err := service.Delete(ctx, memberA, favourites.LibraryID); err != nil {
		t.Fatal(err)
	}
	if listed, err := service.List(ctx, memberA); err != nil || len(listed) != 0 {
		t.Fatalf("List() after delete = %+v, %v", listed, err)
	}
	var items int64
	if err := repositories.DB.Table("library_item").Where("library_id = ?", favourites.LibraryID).Count(&items).Error; err != nil || items != 0 {
		t.Errorf("items left = %d, %v", items, err)
	}
	if found, err := repositories.FindROMByID(ctx, "alpha"); err != nil || found == nil {
		t.Errorf("ROM after deleting its library = %v, %v", found, err)
	}
}

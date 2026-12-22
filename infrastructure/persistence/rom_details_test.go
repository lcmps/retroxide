package persistence

import (
	"context"
	"slices"
	"testing"
	"time"

	authdomain "github.com/lcmps/retroxide/domain/auth"
	"github.com/lcmps/retroxide/domain/identity"
	librariesdomain "github.com/lcmps/retroxide/domain/libraries"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func TestROMDetails(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseROMDetails(t, ctx, repositories, "rd")
}

// exerciseROMDetails stores a ROM's languages and links and when it was added, and reads who
// added it and the shelves it is on, with IDs named by prefix so it can run against a shared
// MySQL database too.
func exerciseROMDetails(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	file := seedDiscFile(t, repositories, ctx, prefix+"-file", 1)
	links := []romdomain.ExternalLink{{Source: "igdb", URL: "https://www.igdb.com/games/x"}, {Source: "manual", URL: "https://vimm.net/manual/1"}}
	before := time.Now().Add(-time.Minute)
	rom := romdomain.ROM{ID: prefix + "-rom", ROMFileID: file.ID, UploaderID: prefix + "-owner", Identity: romdomain.ROMIdentity{
		Title: "Game", Platform: "snes", IdentifiedBy: "hasheous", Confidence: 90, Languages: []string{"English", "French"}, Links: links,
	}}
	if err := repositories.SaveROM(ctx, rom); err != nil {
		t.Fatal(err)
	}
	saved, err := repositories.FindROMByID(ctx, rom.ID)
	if err != nil || saved == nil {
		t.Fatalf("rom = %v, %v", saved, err)
	}
	if !slices.Equal(saved.Identity.Languages, rom.Identity.Languages) || !slices.Equal(saved.Identity.Links, links) {
		t.Fatalf("saved = %+v", saved.Identity)
	}
	if saved.AddedAt == nil || saved.AddedAt.Before(before) || saved.AddedAt.After(time.Now().Add(time.Minute)) {
		t.Fatalf("added at = %v", saved.AddedAt)
	}
	// An update writes the new links and leaves the date the ROM was added alone.
	saved.Identity.Links = links[:1]
	saved.AddedAt = nil
	if err := repositories.UpdateROM(ctx, *saved); err != nil {
		t.Fatal(err)
	}
	if updated, _ := repositories.FindROMByID(ctx, rom.ID); len(updated.Identity.Links) != 1 || updated.AddedAt == nil {
		t.Fatalf("updated = %+v, added %v", updated.Identity.Links, updated.AddedAt)
	}

	username := prefix + "name"
	for _, user := range []authdomain.User{
		{ID: prefix + "-owner", Email: prefix + "-owner@example.test", PasswordHash: "x", Role: identity.RoleUser},
		{ID: prefix + "-named", Email: prefix + "-named@example.test", Username: &username, PasswordHash: "x", Role: identity.RoleUser},
	} {
		if err := repositories.SaveUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{prefix + "-owner": prefix + "-owner@example.test", prefix + "-named": username, prefix + "-gone": ""} {
		if name, err := repositories.UserDisplayName(ctx, id); err != nil || name != want {
			t.Errorf("name of %s = %q, %v; want %q", id, name, err, want)
		}
	}

	for _, shelf := range []librariesdomain.Library{
		{ID: prefix + "-b", UserID: prefix + "-owner", Name: "To play"},
		{ID: prefix + "-a", UserID: prefix + "-owner", Name: "Favourites"},
		{ID: prefix + "-c", UserID: prefix + "-owner", Name: "Empty"},
		{ID: prefix + "-d", UserID: prefix + "-named", Name: "Someone else's"},
	} {
		if err := repositories.SaveLibrary(ctx, shelf); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{prefix + "-a", prefix + "-b", prefix + "-d"} {
		if err := repositories.AddLibraryItem(ctx, id, rom.ID); err != nil {
			t.Fatal(err)
		}
	}
	shelves, err := repositories.ShelvesWithROM(ctx, prefix+"-owner", rom.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, shelf := range shelves {
		names = append(names, shelf.Name)
	}
	if !slices.Equal(names, []string{"Favourites", "To play"}) {
		t.Fatalf("shelves = %v", names)
	}
}

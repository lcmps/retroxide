package persistence

import (
	"slices"
	"testing"

	romapp "github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// A filter selection reaches only what the requester's library shows, even when the filter
// matches other people's ROMs too.
func TestSelectionIsScopedToRequester(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	files := storage.New(t.TempDir())
	for _, rom := range []struct{ id, owner, title, platform string }{
		{"rom-b", "owner", "Zelda", "nes"},
		{"rom-a", "owner", "Mario", "nes"},
		{"rom-c", "owner", "Mario Kart", "snes"},
		{"rom-d", "someone-else", "Mario", "nes"},
	} {
		file := storedROMFile(t, repositories, files, "rf-"+rom.id, rom.id)
		if err := repositories.SaveROM(ctx, romdomain.ROM{ID: rom.id, ROMFileID: file.ID, UploaderID: rom.owner, Identity: romdomain.ROMIdentity{
			Title: rom.title, Platform: rom.platform, IdentifiedBy: "filename",
		}}); err != nil {
			t.Fatal(err)
		}
	}
	service := romapp.NewBulkService(nil, repositories)
	owner := identity.Requester{UserID: "owner", Role: identity.RoleUser}
	search, platform := "mario", "NES"
	for _, test := range []struct {
		name      string
		requester identity.Requester
		filter    romapp.SelectionFilter
		want      []string
	}{
		{"everything, by title", owner, romapp.SelectionFilter{}, []string{"rom-a", "rom-c", "rom-b"}},
		{"search", owner, romapp.SelectionFilter{Search: &search}, []string{"rom-a", "rom-c"}},
		{"platform", owner, romapp.SelectionFilter{Platform: &platform}, []string{"rom-a", "rom-b"}},
		{"administrator", identity.Requester{UserID: "admin", Role: identity.RoleAdmin}, romapp.SelectionFilter{Search: &search, Platform: &platform}, []string{"rom-a", "rom-d"}},
	} {
		got, err := service.Resolve(ctx, test.requester, romapp.Selection{Filter: &test.filter})
		if err != nil || !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, %v; want %v", test.name, got, err, test.want)
		}
	}
}

package factory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	"github.com/lcmps/retroxide/infrastructure/observability"
)

// chdFixture reads one of the CHDs made by chdman.
func chdFixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(chdFixtures, "chd", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestUploadedCHDsAreCheckedAgainstTheirOwnHashes(t *testing.T) {
	cutShort := chdFixture(t, "cd-cdlz.chd")
	flipped := chdFixture(t, "cd-cdlz.chd")
	// Past the header, in the compressed data.
	flipped[len(flipped)/2] ^= 0xff
	oldVersion := chdFixture(t, "cd-cdlz.chd")
	oldVersion[15] = 4
	for _, test := range []struct {
		name    string
		content []byte
		want    romdomain.CHDCheck
		format  romdomain.FileFormat
	}{
		{"good cd", chdFixture(t, "cd-cdzl.chd"), romdomain.CHDCheckOK, romdomain.FormatCHD},
		{"good gd-rom", chdFixture(t, "gd.chd"), romdomain.CHDCheckOK, romdomain.FormatCHD},
		{"good, but no disc", chdFixture(t, "raw-zstd.chd"), romdomain.CHDCheckOK, romdomain.FormatFile},
		{"wrong hash", damageHash(chdFixture(t, "cd-cdfl.chd")), romdomain.CHDCheckMismatch, romdomain.FormatCHD},
		{"damaged data", flipped, romdomain.CHDCheckDamaged, romdomain.FormatFile},
		{"cut short", cutShort[:len(cutShort)/2], romdomain.CHDCheckDamaged, romdomain.FormatFile},
		{"older version", oldVersion, romdomain.CHDCheckUnavailable, romdomain.FormatFile},
		{"cartridge", []byte("not a CHD"), "", romdomain.FormatFile},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, nil)
			// It is kept whatever the outcome.
			if got := indexCHD(t, service, repositories, files, test.content); got.CHDCheck != test.want || got.Format != test.format {
				t.Fatalf("check = %q, format %s; want %q, %s", got.CHDCheck, got.Format, test.want, test.format)
			}
		})
	}
}

// TestCHDsStoredBeforeChecksAreCheckedOnRequest checks an older CHD when its metadata is fetched.
func TestCHDsStoredBeforeChecksAreCheckedOnRequest(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	disc := indexCHD(t, service, repositories, files, chdFixture(t, "cd-cdzl.chd"))
	damaged := chdFixture(t, "cd-cdlz.chd")
	damaged[len(damaged)/2] ^= 0xff
	broken := indexCHD(t, service, repositories, files, damaged)
	cartridgeFile := indexCHD(t, service, repositories, files, []byte("a cartridge"))
	if err := repositories.DB.Exec("UPDATE rom_file SET chd_check = NULL").Error; err != nil {
		t.Fatal(err)
	}
	var queued []string
	roms := rom.NewService(repositories, files, observability.NewAuditLogger(nil), nil).
		WithCHDCheck(func(_ context.Context, romFileID string) { queued = append(queued, romFileID) })
	for file, name := range map[string]string{disc.ID: "a.chd", broken.ID: "b.chd", cartridgeFile.ID: "c.sfc"} {
		romID := nameDisc(t, repositories, findFile(t, repositories, file), name)
		// Without a metadata service the fetch fails, but the check was queued already.
		_, _ = roms.Scrape(ctx, identity.Requester{UserID: "system", Role: identity.RoleAdmin}, romID)
	}
	slices.Sort(queued)
	if want := []string{disc.ID, broken.ID}; !slices.Equal(queued, slices.Sorted(slices.Values(want))) {
		t.Fatalf("queued = %v, want %v", queued, want)
	}
	checks := fileChecks{appdat.NewVerifier(repositories, files, nil), service}
	for _, id := range append(queued, cartridgeFile.ID) {
		if err := checks.Verify(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]romdomain.CHDCheck{disc.ID: romdomain.CHDCheckOK, broken.ID: romdomain.CHDCheckDamaged, cartridgeFile.ID: ""} {
		if got := findFile(t, repositories, id).CHDCheck; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	// Checked once, it is not queued again.
	queued = nil
	_, _ = roms.Scrape(ctx, identity.Requester{UserID: "system", Role: identity.RoleAdmin}, "rom-"+disc.ID[len(disc.ID)-8:])
	if len(queued) != 0 {
		t.Errorf("queued again: %v", queued)
	}
}

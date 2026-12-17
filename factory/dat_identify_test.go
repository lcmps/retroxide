package factory

import (
	"context"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// guessedROM adds a ROM for file as identification from its filename leaves one: titled after
// the file, on the platform its extension suggests.
func guessedROM(t *testing.T, repositories *persistence.Repositories, file romdomain.ROMFile, platform, title, identifiedBy string) string {
	t.Helper()
	romID := "rom-" + file.ID[len(file.ID)-8:]
	if err := repositories.SaveROM(context.Background(), romdomain.ROM{
		ID: romID, ROMFileID: file.ID, UploaderID: "system",
		Identity: romdomain.ROMIdentity{Title: title, Platform: platform, IdentifiedBy: identifiedBy, Confidence: 70},
	}); err != nil {
		t.Fatal(err)
	}
	return romID
}

func findROM(t *testing.T, repositories *persistence.Repositories, romID string) romdomain.ROMIdentity {
	t.Helper()
	rom, err := repositories.FindROMByID(context.Background(), romID)
	if err != nil || rom == nil {
		t.Fatalf("rom %s = %+v, %v", romID, rom, err)
	}
	return rom.Identity
}

var (
	ps2Disc   = []byte("a PlayStation 2 DVD image")
	sharedISO = []byte("an image two platforms list")
	cartridge = []byte("a Game Boy cartridge")
)

// identifyFixture is a library with DATs for PlayStation, PlayStation 2, Xbox 360 and Game Boy.
func identifyFixture(t *testing.T) (*persistence.Repositories, *storage.Filesystem, *appdat.Verifier) {
	t.Helper()
	_, repositories, files := compressionFixture(t, nil)
	entry := func(name string, content []byte) []datdomain.Entry {
		sha, crc := sum(content)
		return []datdomain.Entry{{Name: name, Size: int64(len(content)), SHA1: sha, CRC32: crc}}
	}
	activateDAT(t, repositories, "psx", datdomain.TracksFirst, datGame{"Other (USA)", entry("Other (USA).bin", []byte("another disc"))})
	activateDAT(t, repositories, "ps2", datdomain.TracksAll,
		datGame{"Grand Racer (Europe) (En,Fr,De) (Disc 1)", entry("Grand Racer (Europe) (En,Fr,De) (Disc 1).iso", ps2Disc)},
		datGame{"Shared (USA)", entry("Shared (USA).iso", sharedISO)},
	)
	activateDAT(t, repositories, "xbox360", datdomain.TracksAll, datGame{"Shared (Japan)", entry("Shared (Japan).iso", sharedISO)})
	activateDAT(t, repositories, "gb", datdomain.TracksAll, datGame{"Pocket Quest (USA, Europe) (Rev 1)", entry("Pocket Quest (USA, Europe) (Rev 1).gb", cartridge)})
	return repositories, files, appdat.NewVerifier(repositories, files, nil)
}

func TestIdentifyFromDATs(t *testing.T) {
	repositories, files, verifier := identifyFixture(t)

	// An ISO filed as PlayStation moves to the one platform whose DAT knows it.
	iso := storeFile(t, repositories, files, ps2Disc)
	romID := guessedROM(t, repositories, iso, "psx", "grand racer", romdomain.IdentifiedByFilename)
	got := verification(t, repositories, verifier, iso.ID)
	if got.Status != datdomain.StatusVerified || got.Platform != "ps2" || got.Game != "Grand Racer (Europe) (En,Fr,De) (Disc 1)" {
		t.Fatalf("moved file = %+v", got)
	}
	identity := findROM(t, repositories, romID)
	if identity.Platform != "ps2" || identity.Title != "Grand Racer" || identity.Region == nil || *identity.Region != "Europe" ||
		identity.IdentifiedBy != romdomain.IdentifiedByDAT || identity.Confidence != 95 {
		t.Fatalf("moved rom = %+v", identity)
	}
	// Checking again changes nothing.
	verification(t, repositories, verifier, iso.ID)
	if again := findROM(t, repositories, romID); again.Platform != "ps2" || again.Title != "Grand Racer" {
		t.Fatalf("checked again = %+v", again)
	}

	// A cartridge verified on its own platform takes the DAT's name.
	gb := storeFile(t, repositories, files, cartridge)
	gbROM := guessedROM(t, repositories, gb, "gb", "pocket_quest_rev1", romdomain.IdentifiedByFilename)
	verification(t, repositories, verifier, gb.ID)
	if identity := findROM(t, repositories, gbROM); identity.Platform != "gb" || identity.Title != "Pocket Quest" || identity.Region == nil ||
		*identity.Region != "USA, Europe" || identity.IdentifiedBy != romdomain.IdentifiedByDAT {
		t.Fatalf("named rom = %+v", identity)
	}
}

func TestIdentifyLeavesROMsAlone(t *testing.T) {
	for _, test := range []struct {
		name         string
		content      []byte
		identifiedBy string
	}{
		{"named by hand", ps2Disc, romdomain.IdentifiedByManual},
		{"named by a metadata fetch", ps2Disc, "hasheous"},
		{"listed by two platforms", sharedISO, romdomain.IdentifiedByFilename},
		{"listed by none", []byte("a homebrew nobody listed"), romdomain.IdentifiedByFilename},
	} {
		t.Run(test.name, func(t *testing.T) {
			repositories, files, verifier := identifyFixture(t)
			file := storeFile(t, repositories, files, test.content)
			romID := guessedROM(t, repositories, file, "psx", "kept title", test.identifiedBy)
			verification(t, repositories, verifier, file.ID)
			if identity := findROM(t, repositories, romID); identity.Platform != "psx" || identity.Title != "kept title" || identity.IdentifiedBy != test.identifiedBy {
				t.Fatalf("rom = %+v", identity)
			}
		})
	}
}

func TestIdentifyDiscFromAnotherDAT(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil)
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	cueBin, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := repositories.FindDiscTracks(ctx, cueBin.ID)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("tracks = %+v, %v", tracks, err)
	}
	// No DAT for PlayStation; Saturn's lists the disc's data track, as libretro's do.
	activateDAT(t, repositories, "saturn", datdomain.TracksFirst, datGame{"Star Pilot (Japan) (Disc 1)", []datdomain.Entry{{Name: "Star Pilot (Japan) (Disc 1) (Track 1).bin", Size: tracks[0].Size, SHA1: tracks[0].Hash.SHA1}}})
	romID := guessedROM(t, repositories, cueBin, "psx", "Game", romdomain.IdentifiedByFilename)
	if got := verification(t, repositories, verifier, cueBin.ID); got.Status != datdomain.StatusVerified || got.Platform != "saturn" {
		t.Fatalf("disc = %+v", got)
	}
	if identity := findROM(t, repositories, romID); identity.Platform != "saturn" || identity.Title != "Star Pilot" || *identity.Region != "Japan" {
		t.Fatalf("disc rom = %+v", identity)
	}
}

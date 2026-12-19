package factory

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/discs"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	romhash "github.com/lcmps/retroxide/infrastructure/hash"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

// gameISO is an ISO 9660 image whose root directory holds the file name with content, followed by
// filler that makes each image different.
func gameISO(name, content, filler string) []byte {
	const sectors, rootSector, fileSector = 40, 18, 20
	image := make([]byte, sectors*romdomain.ISOSectorBytes)
	sector := func(number int) []byte { return image[number*romdomain.ISOSectorBytes:] }
	record := func(target []byte, name string, lba, size uint32, flags byte) int {
		length := (33 + len(name) + 1) / 2 * 2
		target[0], target[25], target[32] = byte(length), flags, byte(len(name))
		binary.LittleEndian.PutUint32(target[2:], lba)
		binary.BigEndian.PutUint32(target[6:], lba)
		binary.LittleEndian.PutUint32(target[10:], size)
		binary.BigEndian.PutUint32(target[14:], size)
		copy(target[33:], name)
		return length
	}
	descriptor := sector(romdomain.VolumeDescriptorSector)
	copy(descriptor, "\x01CD001\x01")
	record(descriptor[156:], "\x00", rootSector, 2*romdomain.ISOSectorBytes, 2)
	copy(sector(romdomain.VolumeDescriptorSector+1), "\xffCD001\x01")
	// The file is in the directory's second sector: records do not cross sectors.
	root := sector(rootSector)
	root = root[record(root, "\x00", rootSector, 2*romdomain.ISOSectorBytes, 2):]
	root = root[record(root, "\x01", rootSector, 2*romdomain.ISOSectorBytes, 2):]
	record(root, "MOVIES", 30, romdomain.ISOSectorBytes, 2)
	record(sector(rootSector+1), name+";1", fileSector, uint32(len(content)), 0)
	copy(sector(fileSector), content)
	copy(sector(sectors-1), filler)
	return image
}

// rawTrack wraps an ISO's sectors as MODE2/2352 ones, as a PlayStation disc's track file has them.
func rawTrack(image []byte) []byte {
	var track bytes.Buffer
	for number := 0; len(image) > 0; number++ {
		track.WriteString("\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x00")
		frame := number + 150
		bcd := func(value int) byte { return byte(value/10<<4 | value%10) }
		track.Write([]byte{bcd(frame / 75 / 60), bcd(frame / 75 % 60), bcd(frame % 75), 2, 0, 0, 8, 0, 0, 0, 8, 0})
		track.Write(image[:romdomain.ISOSectorBytes])
		track.Write(make([]byte, 280))
		image = image[romdomain.ISOSectorBytes:]
	}
	return track.Bytes()
}

const racerCNF = "BOOT2 = cdrom0:\\SLUS_203.12;1\r\nVER = 1.00\r\n"

// storeNamedDisc stores an uploaded image, indexes it, and gives it a guessed ROM on PlayStation.
func storeNamedDisc(t *testing.T, service *discs.Service, repositories *persistence.Repositories, files *storage.Filesystem, content []byte, filename string) (string, string) {
	t.Helper()
	file := storeFile(t, repositories, files, content)
	if err := service.Index(context.Background(), file, "disc"); err != nil {
		t.Fatal(err)
	}
	return file.ID, nameDisc(t, repositories, file, filename)
}

func nameDisc(t *testing.T, repositories *persistence.Repositories, file romdomain.ROMFile, filename string) string {
	t.Helper()
	romID := guessedROM(t, repositories, file, "psx", "bad name", romdomain.IdentifiedByFilename)
	if err := repositories.RecordDisc(context.Background(), romdomain.ROMDisc{ROMID: romID, ROMFileID: file.ID, Number: 1, Filename: filename}); err != nil {
		t.Fatal(err)
	}
	return romID
}

// compressed compresses image with chdman-go, as a CD or a DVD, and returns the CHD.
func compressed(t *testing.T, image []byte, sheet string) []byte {
	t.Helper()
	directory := t.TempDir()
	source, output := filepath.Join(directory, "disc.bin"), filepath.Join(directory, "disc.chd")
	if err := os.WriteFile(source, image, 0o600); err != nil {
		t.Fatal(err)
	}
	compressor, err := discimage.NewCompressor(), error(nil)
	if sheet == "" {
		err = compressor.CompressDVD(context.Background(), source, output, nil)
	} else {
		cue := filepath.Join(directory, "disc.cue")
		if err := os.WriteFile(cue, []byte(sheet), 0o600); err != nil {
			t.Fatal(err)
		}
		err = compressor.Compress(context.Background(), cue, output, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	chd, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	return chd
}

const rawSheet = "FILE \"disc.bin\" BINARY\n  TRACK 01 MODE2/2352\n    INDEX 01 00:00:00\n"

func serialDAT(t *testing.T, repositories *persistence.Repositories, platform string, games map[string]string) {
	t.Helper()
	ctx := context.Background()
	file, err := repositories.CreateDATFile(ctx, appdat.File{Platform: platform, Source: datdomain.SourceLibretro, Kind: datdomain.KindRedump, SHA256: platform, Tracks: datdomain.TracksFirst})
	if err != nil {
		t.Fatal(err)
	}
	var batch []appdat.ImportGame
	for name, serial := range games {
		entries := []datdomain.Entry{{Name: name + ".bin", Size: 1, SHA1: sha1Hex([]byte(name))}}
		game := datdomain.NewGame(name, "", "", entries)
		game.Serials = []string{romdomain.SerialKey(serial)}
		batch = append(batch, appdat.ImportGame{Game: game, Entries: entries})
	}
	if err := repositories.AppendDATGames(ctx, file.ID, batch); err != nil {
		t.Fatal(err)
	}
	if err := repositories.ActivateDATFile(ctx, file); err != nil {
		t.Fatal(err)
	}
}

func TestIdentifyBySerial(t *testing.T) {
	racer := func(filler string) []byte { return gameISO("SYSTEM.CNF", racerCNF, filler) }
	for _, test := range []struct {
		name     string
		content  []byte
		filename string
		tracks   bool
	}{
		{"iso", racer("iso"), "x.iso", false},
		{"raw bin", rawTrack(racer("raw")), "x.bin", false},
		{"cue/bin", rawTrack(racer("tracks")), "x.cue", true},
		{"cd chd", compressed(t, rawTrack(racer("cd")), rawSheet), "x.chd", false},
		{"dvd chd", compressed(t, racer("dvd"), ""), "x.chd", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			service, repositories, files := compressionFixture(t, nil)
			serialDAT(t, repositories, "ps2", map[string]string{
				"Grand Racer (USA)": "SLUS-20312", "Grand Racer (USA) (Rev 1)": "SLUS-20312-0",
				"Other Demo (USA) (Demo)": "SLUS-20312", "Another (USA)": "SLUS-20313",
			})
			verifier := appdat.NewVerifier(repositories, files, nil).WithSerials(service)
			var fileID, romID string
			if test.tracks {
				hash, _ := romhash.New().Hash(test.content)
				key, err := files.Write(ctx, hash.SHA256, test.content)
				if err != nil {
					t.Fatal(err)
				}
				file, err := service.Assemble(ctx, "x.cue", rawSheet, []discs.Part{{Name: "disc.bin", StoragePath: key, Size: int64(len(test.content)), Hash: hash}}, false)
				if err != nil {
					t.Fatal(err)
				}
				fileID, romID = file.ID, nameDisc(t, repositories, file, test.filename)
			} else {
				fileID, romID = storeNamedDisc(t, service, repositories, files, test.content, test.filename)
			}
			got := verification(t, repositories, verifier, fileID)
			// Named after the game, but the dump itself is still one the DAT does not know.
			if got.Platform != "ps2" || got.Status != datdomain.StatusUnknown || got.Serial == nil || got.Serial.Serial != "SLUS-20312" {
				t.Fatalf("file = %+v, serial %+v", got, got.Serial)
			}
			identity := findROM(t, repositories, romID)
			if identity.Title != "Grand Racer" || identity.Region == nil || *identity.Region != "USA" || identity.IdentifiedBy != romdomain.IdentifiedByDAT {
				t.Fatalf("rom = %+v", identity)
			}
		})
	}
}

func TestSerialWithoutAMatchingGame(t *testing.T) {
	for _, test := range []struct {
		name, file, content string
		games               map[string]string
		platform            string
	}{
		{"no DAT yet", "SYSTEM.CNF", racerCNF, nil, "ps2"},
		{"not in the DAT", "SYSTEM.CNF", racerCNF, map[string]string{"Another (USA)": "SLUS-20313"}, "ps2"},
		{"used by two games", "SYSTEM.CNF", racerCNF, map[string]string{"One (USA)": "SLUS-20312", "Two (USA)": "SLUS-20312"}, "ps2"},
		{"psp", "UMD_DATA.BIN", "ULUS-10351|0000|0001|G", nil, "psp"},
		{"no serial", "SYSTEM.CNF", "BOOT = cdrom:\\MAIN.EXE;1", nil, "psx"},
		{"another file", "README.TXT", racerCNF, nil, "psx"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, nil)
			if test.games != nil {
				serialDAT(t, repositories, test.platform, test.games)
			}
			asked := ""
			verifier := appdat.NewVerifier(repositories, files, nil).WithSerials(service).
				OnMissingDAT(func(_ context.Context, platform string) { asked = platform })
			fileID, romID := storeNamedDisc(t, service, repositories, files, gameISO(test.file, test.content, test.name), "x.iso")
			verification(t, repositories, verifier, fileID)
			identity := findROM(t, repositories, romID)
			if identity.Platform != test.platform || identity.Title != "bad name" || identity.IdentifiedBy != romdomain.IdentifiedByFilename {
				t.Fatalf("rom = %+v, want it only moved to %s", identity, test.platform)
			}
			if test.games == nil && asked != test.platform {
				t.Fatalf("asked for the DAT of %q, want %s", asked, test.platform)
			}
			// A DAT arriving later names the ROM.
			if test.platform == "ps2" && test.games == nil {
				serialDAT(t, repositories, "ps2", map[string]string{"Grand Racer (USA)": "SLUS-20312"})
				if _, err := verifier.VerifyPlatform(context.Background(), "ps2"); err != nil {
					t.Fatal(err)
				}
				if identity := findROM(t, repositories, romID); identity.Title != "Grand Racer" {
					t.Fatalf("rom once the DAT is there = %+v", identity)
				}
			}
		})
	}
}

// TestSerialsOfDiscsThatDisagree moves a title by its first disc only, rather than back and forth.
func TestSerialsOfDiscsThatDisagree(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil).WithSerials(service)
	_, romID := storeNamedDisc(t, service, repositories, files, gameISO("SYSTEM.CNF", racerCNF, "1"), "x1.iso")
	second := storeFile(t, repositories, files, gameISO("SYSTEM.CNF", "BOOT = cdrom:\\SLUS_005.94;1", "2"))
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: romID, ROMFileID: second.ID, Number: 2, Filename: "x2.iso"}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := verifier.VerifyPlatform(ctx, "psx"); err != nil {
			t.Fatal(err)
		}
		verification(t, repositories, verifier, second.ID)
	}
	if identity := findROM(t, repositories, romID); identity.Platform != "ps2" {
		t.Fatalf("rom = %+v", identity)
	}
}

// TestDATsImportedBeforeSerialsAreReadAgain imports a cached DAT again only when it was imported
// by a version that did not keep serials.
func TestDATsImportedBeforeSerialsAreReadAgain(t *testing.T) {
	ctx := context.Background()
	fixture := newDATFixture(t, true)
	fixture.importer.Missing(ctx, "nes")
	fixture.importer.RunOnce(ctx)
	first := fixture.active(t)
	refresh := func() *appdat.File {
		if err := fixture.importer.RefreshAll(ctx, false); err != nil {
			t.Fatal(err)
		}
		fixture.importer.RunOnce(ctx)
		return fixture.active(t)
	}
	if again := refresh(); again.ID != first.ID || first.Reader != appdat.ReaderVersion {
		t.Fatalf("a current DAT was imported again: %+v, then %+v", first, again)
	}
	if err := fixture.repositories.DB.Model(&persistence.DATFileModel{}).Where("id = ?", first.ID).Update("reader", 0).Error; err != nil {
		t.Fatal(err)
	}
	if again := refresh(); again.ID == first.ID || again.Reader != appdat.ReaderVersion {
		t.Fatalf("an older import was kept: %+v", again)
	}
}

func TestDamagedDirectoriesHaveNoSerial(t *testing.T) {
	service, repositories, files := compressionFixture(t, nil)
	for index, damage := range []func([]byte) []byte{
		func(image []byte) []byte {
			binary.LittleEndian.PutUint32(image[16*2048+158:], 0xfffffff0)
			return image
		},
		func(image []byte) []byte {
			binary.LittleEndian.PutUint32(image[16*2048+166:], 0xffffffff)
			return image
		},
		func(image []byte) []byte { image[19*2048] = 255; image[19*2048+32] = 255; return image },
		func(image []byte) []byte { return image[:17*2048] },
		func(image []byte) []byte { return []byte(strings.Repeat("x", 100)) },
	} {
		file := storeFile(t, repositories, files, damage(gameISO("SYSTEM.CNF", "nothing here", fmt.Sprint(index))))
		if serial, err := service.DiscSerial(context.Background(), file.ID); err != nil || serial != (romdomain.DiscSerial{}) {
			t.Errorf("damage %d = %+v, %v", index, serial, err)
		}
	}
}

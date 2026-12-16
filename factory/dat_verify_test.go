package factory

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/discs"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	romhash "github.com/lcmps/retroxide/infrastructure/hash"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

type recordedEvents struct {
	mu     sync.Mutex
	events []auditdomain.Event
}

func (recorded *recordedEvents) Record(_ context.Context, event auditdomain.Event) {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	recorded.events = append(recorded.events, event)
}

func (recorded *recordedEvents) count(action string) int {
	recorded.mu.Lock()
	defer recorded.mu.Unlock()
	count := 0
	for _, event := range recorded.events {
		if event.Action == action {
			count++
		}
	}
	return count
}

type datGame struct {
	name    string
	entries []datdomain.Entry
}

// activateDAT imports games as platform's active DAT.
func activateDAT(t *testing.T, repositories *persistence.Repositories, platform string, tracks datdomain.Tracks, games ...datGame) appdat.File {
	t.Helper()
	ctx := context.Background()
	file, err := repositories.CreateDATFile(ctx, appdat.File{Platform: platform, Source: datdomain.SourceUpload, Kind: datdomain.KindOther, SHA256: fmt.Sprint(len(games)), Tracks: tracks})
	if err != nil {
		t.Fatal(err)
	}
	if err := repositories.StartDATImport(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	var batch []appdat.ImportGame
	for _, game := range games {
		batch = append(batch, appdat.ImportGame{Game: datdomain.NewGame(game.name, "", "", game.entries), Entries: game.entries})
	}
	if err := repositories.AppendDATGames(ctx, file.ID, batch); err != nil {
		t.Fatal(err)
	}
	file.Games = len(games)
	if err := repositories.ActivateDATFile(ctx, file); err != nil {
		t.Fatal(err)
	}
	return file
}

func addROM(t *testing.T, repositories *persistence.Repositories, file romdomain.ROMFile, platform, filename string) {
	t.Helper()
	romID := "rom-" + file.ID[len(file.ID)-8:]
	if err := repositories.SaveROM(context.Background(), romdomain.ROM{
		ID: romID, ROMFileID: file.ID, UploaderID: "system", Identity: romdomain.ROMIdentity{Title: "Game", Platform: platform, IdentifiedBy: "test"},
	}); err != nil {
		t.Fatal(err)
	}
	if filename != "" {
		if err := repositories.DB.Create(&persistence.UploadModel{ID: "upl-" + romID, UploaderID: "system", OriginalFilename: filename, Status: "completed", ROMID: &romID}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func verification(t *testing.T, repositories *persistence.Repositories, verifier *appdat.Verifier, fileID string) *appdat.VerifiableFile {
	t.Helper()
	if err := verifier.Verify(context.Background(), fileID); err != nil {
		t.Fatal(err)
	}
	file, err := repositories.VerifiableFile(context.Background(), fileID)
	if err != nil || file == nil {
		t.Fatalf("file %s = %+v, %v", fileID, file, err)
	}
	return file
}

func sum(content []byte) (string, string) {
	digest := sha1.Sum(content)
	return hex.EncodeToString(digest[:]), fmt.Sprintf("%08x", crc32.ChecksumIEEE(content))
}

func TestVerifyHeaderedCartridges(t *testing.T) {
	_, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil)
	body := bytes.Repeat([]byte("cartridge"), 4096)
	bodySHA, bodyCRC := sum(body)
	withHeader := func(header []byte, size int) []byte {
		file := make([]byte, size)
		copy(file, header)
		return append(file, body...)
	}
	nesFile := withHeader([]byte("NES\x1a\x02\x01"), 16)
	a7800File := withHeader(append([]byte{1}, []byte("ATARI7800")...), 128)
	snesBody := make([]byte, 8192)
	copy(snesBody, body)
	snesSHA, _ := sum(snesBody)
	snesFile := append(make([]byte, 512), snesBody...)
	headeredSHA, _ := sum(a7800File)

	activateDAT(t, repositories, "nes", datdomain.TracksAll, datGame{"Body (USA)", []datdomain.Entry{{Name: "Body (USA).nes", Size: int64(len(body)), SHA1: bodySHA, CRC32: bodyCRC}}})
	activateDAT(t, repositories, "snes", datdomain.TracksAll, datGame{"Snes Body (USA)", []datdomain.Entry{{Name: "Snes Body (USA).sfc", Size: 8192, SHA1: snesSHA}}})
	// The 7800 DAT lists the headered dump, as libretro's does, and a headerless one known by
	// its CRC alone.
	activateDAT(t, repositories, "a7800", datdomain.TracksAll,
		datGame{"Headered (USA)", []datdomain.Entry{{Name: "Headered (USA).a78", Size: int64(len(a7800File)), SHA1: headeredSHA}}},
		datGame{"CRC Only (USA)", []datdomain.Entry{{Name: "CRC Only (USA).bin", Size: int64(len(body)) + 1, CRC32: "00000000"}}},
	)

	for _, check := range []struct {
		platform string
		content  []byte
		game     string
	}{
		{"nes", nesFile, "Body (USA)"},
		{"nes", body, "Body (USA)"},
		{"snes", snesFile, "Snes Body (USA)"},
		{"a7800", a7800File, "Headered (USA)"},
	} {
		file := storeFile(t, repositories, files, check.content)
		addROM(t, repositories, file, check.platform, "")
		got := verification(t, repositories, verifier, file.ID)
		if got.Status != datdomain.StatusVerified || got.Game != check.game {
			t.Errorf("%s (%d bytes) = %s %q, want verified %q", check.platform, len(check.content), got.Status, got.Game, check.game)
		}
		if got.HeaderlessSHA1 == "" {
			t.Errorf("%s: headerless hash not kept", check.platform)
		}
	}

	// Matched by CRC and size without the header, when the DAT has no SHA-1.
	crcBody := bytes.Repeat([]byte{7}, 1000)
	_, crcBodyCRC := sum(crcBody)
	activateDAT(t, repositories, "lynx", datdomain.TracksAll, datGame{"Lynx Game (USA)", []datdomain.Entry{{Name: "Lynx Game (USA).lnx", Size: 1000, CRC32: crcBodyCRC}}})
	lynx := storeFile(t, repositories, files, append(append([]byte("LYNX"), make([]byte, 60)...), crcBody...))
	addROM(t, repositories, lynx, "lynx", "")
	if got := verification(t, repositories, verifier, lynx.ID); got.Status != datdomain.StatusVerified || got.Game != "Lynx Game (USA)" {
		t.Errorf("lynx by headerless CRC = %+v", got)
	}

	// A file whose header was edited still verifies by its contents.
	edited := withHeader([]byte("NES\x1a\x08\x09\x0a"), 16)
	file := storeFile(t, repositories, files, edited)
	addROM(t, repositories, file, "nes", "")
	if got := verification(t, repositories, verifier, file.ID); got.Status != datdomain.StatusVerified {
		t.Errorf("edited header = %+v", got)
	}
}

func TestVerifyResults(t *testing.T) {
	ctx := context.Background()
	_, repositories, files := compressionFixture(t, nil)
	events := &recordedEvents{}
	var missing []string
	verifier := appdat.NewVerifier(repositories, files, nil).WithAudit(events).OnMissingDAT(func(_ context.Context, platform string) {
		missing = append(missing, platform)
	})
	shared := []byte("a dump listed under three names")
	sharedSHA, sharedCRC := sum(shared)
	entry := func(name string) []datdomain.Entry {
		return []datdomain.Entry{{Name: name, Size: int64(len(shared)), SHA1: sharedSHA, CRC32: sharedCRC}}
	}
	bad := []byte("a known bad dump")
	badSHA, _ := sum(bad)
	activateDAT(t, repositories, "gb", datdomain.TracksAll,
		datGame{"Zeta (USA) (Beta)", entry("Zeta (USA) (Beta).gb")},
		datGame{"Alpha Long Name (USA)", entry("Alpha Long Name (USA).gb")},
		datGame{"Beta (USA)", entry("Beta (USA).gb")},
		datGame{"Broken (USA)", []datdomain.Entry{{Name: "Broken (USA) [b].gb", Size: int64(len(bad)), SHA1: badSHA, Bad: true}}},
	)

	// One hash in several games: a game without flags, then the shortest name.
	file := storeFile(t, repositories, files, shared)
	addROM(t, repositories, file, "gb", "")
	for range 3 {
		if got := verification(t, repositories, verifier, file.ID); got.Status != datdomain.StatusVerified || got.Game != "Beta (USA)" || got.Flags != nil {
			t.Fatalf("tie = %s %q %v", got.Status, got.Game, got.Flags)
		}
	}

	// A known bad dump is verified and flagged, and reported once.
	broken := storeFile(t, repositories, files, bad)
	addROM(t, repositories, broken, "gb", "")
	for range 2 {
		if got := verification(t, repositories, verifier, broken.ID); got.Status != datdomain.StatusVerified || !slices.Equal(got.Flags, []datdomain.Flag{datdomain.FlagBad}) {
			t.Fatalf("bad dump = %+v", got)
		}
	}
	if count := events.count(auditdomain.ActionROMBadDump); count != 1 {
		t.Fatalf("bad dump reported %d times", count)
	}

	unknown := storeFile(t, repositories, files, []byte("never dumped"))
	addROM(t, repositories, unknown, "gb", "")
	if got := verification(t, repositories, verifier, unknown.ID); got.Status != datdomain.StatusUnknown || got.Game != "" {
		t.Fatalf("unknown = %+v", got)
	}

	noDAT := storeFile(t, repositories, files, []byte("a switch game"))
	addROM(t, repositories, noDAT, "switch", "")
	if got := verification(t, repositories, verifier, noDAT.ID); got.Status != datdomain.StatusNoDAT || !slices.Equal(missing, []string{"switch"}) {
		t.Fatalf("no DAT = %+v, missing %v", got, missing)
	}

	// A file without a ROM, such as a BIOS, is left unchecked.
	bios := storeFile(t, repositories, files, []byte("bios"))
	if err := verifier.Verify(ctx, bios.ID); err != nil {
		t.Fatal(err)
	}
	var unchecked int64
	if err := repositories.DB.Model(&persistence.ROMFileModel{}).Where("id = ? AND dat_status IS NULL", bios.ID).Count(&unchecked).Error; err != nil || unchecked != 1 {
		t.Fatalf("the BIOS file was checked: %d, %v", unchecked, err)
	}

	// Checking a platform checks each of its files.
	if checked, err := verifier.VerifyPlatform(ctx, "gb"); err != nil || checked != 3 {
		t.Fatalf("platform = %d, %v", checked, err)
	}
}

func TestVerifyDiscs(t *testing.T) {
	ctx := context.Background()

	// A CUE/BIN set, and the same disc again as a CHD in another library.
	service, repositories, files := compressionFixture(t, nil)
	verifier := appdat.NewVerifier(repositories, files, nil)
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	cueBin, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	addROM(t, repositories, cueBin, "psx", "")
	tracks, err := repositories.FindDiscTracks(ctx, cueBin.ID)
	if err != nil || len(tracks) < 2 || tracks[1].Mode != "AUDIO" {
		t.Fatalf("tracks = %+v, %v", tracks, err)
	}
	game := func(changed int) datGame {
		entries := []datdomain.Entry{{Name: "Game (USA).cue", SHA1: "0123456789012345678901234567890123456789"}}
		for _, track := range tracks {
			sha := track.Hash.SHA1
			if track.Number == changed {
				sha = "ffffffffffffffffffffffffffffffffffffffff"
			}
			entries = append(entries, datdomain.Entry{Name: fmt.Sprintf("Game (USA) (Track %d).bin", track.Number), Size: track.Size, SHA1: sha})
		}
		return datGame{"Game (USA)", entries}
	}
	activateDAT(t, repositories, "psx", datdomain.TracksAll, game(0))
	if got := verification(t, repositories, verifier, cueBin.ID); got.Status != datdomain.StatusVerified || got.Game != "Game (USA)" {
		t.Fatalf("cue/bin = %+v", got)
	}
	// One audio track changed: every track must match.
	activateDAT(t, repositories, "psx", datdomain.TracksAll, game(2))
	if got := verification(t, repositories, verifier, cueBin.ID); got.Status != datdomain.StatusMismatch || got.Game != "Game (USA)" {
		t.Fatalf("changed audio track under an all-track DAT = %+v", got)
	}
	// A DAT of first tracks only, as libretro's, checks the data track alone.
	activateDAT(t, repositories, "psx", datdomain.TracksFirst, datGame{"Game (USA)", []datdomain.Entry{{Name: "Game (USA) (Track 1).bin", SHA1: tracks[0].Hash.SHA1}}})
	if got := verification(t, repositories, verifier, cueBin.ID); got.Status != datdomain.StatusVerified {
		t.Fatalf("changed audio track under a first-track DAT = %+v", got)
	}

	_, chdRepositories, chdFiles := compressionFixture(t, nil)
	content, err := os.ReadFile(filepath.Join(chdFixtures, "chd", "cd-cdzl.chd"))
	if err != nil {
		t.Fatal(err)
	}
	chdFile := storeFile(t, chdRepositories, chdFiles, content)
	indexDisc(t, chdRepositories, chdFiles, chdFile)
	addROM(t, chdRepositories, chdFile, "psx", "")
	activateDAT(t, chdRepositories, "psx", datdomain.TracksAll, game(0))
	if got := verification(t, chdRepositories, appdat.NewVerifier(chdRepositories, chdFiles, nil), chdFile.ID); got.Status != datdomain.StatusVerified {
		t.Fatalf("chd = %+v", got)
	}

	// A DVD CHD is checked by its one track, which is the ISO.
	_, dvdRepositories, dvdFiles := compressionFixture(t, nil)
	image := isoImage(40)
	directory := t.TempDir()
	isoPath, chdPath := filepath.Join(directory, "game.iso"), filepath.Join(directory, "game.chd")
	if err := os.WriteFile(isoPath, image, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := discimage.NewCompressor().CompressDVD(ctx, isoPath, chdPath, nil); err != nil {
		t.Fatal(err)
	}
	dvdContent, _ := os.ReadFile(chdPath)
	dvd := storeFile(t, dvdRepositories, dvdFiles, dvdContent)
	indexDisc(t, dvdRepositories, dvdFiles, dvd)
	addROM(t, dvdRepositories, dvd, "ps2", "")
	isoSHA, _ := sum(image)
	activateDAT(t, dvdRepositories, "ps2", datdomain.TracksFirst, datGame{"DVD Game (USA)", []datdomain.Entry{{Name: "DVD Game (USA).iso", SHA1: isoSHA}}})
	if got := verification(t, dvdRepositories, appdat.NewVerifier(dvdRepositories, dvdFiles, nil), dvd.ID); got.Status != datdomain.StatusVerified || got.Game != "DVD Game (USA)" {
		t.Fatalf("dvd chd = %+v", got)
	}

	// A 2048-byte ISO of a CD system is not what Redump hashes; a CSO cannot be checked.
	_, isoRepositories, isoFiles := compressionFixture(t, nil)
	isoVerifier := appdat.NewVerifier(isoRepositories, isoFiles, nil)
	activateDAT(t, isoRepositories, "psx", datdomain.TracksAll, game(0))
	activateDAT(t, isoRepositories, "psp", datdomain.TracksFirst, datGame{"Portable (USA)", []datdomain.Entry{{Name: "Portable (USA).iso", SHA1: isoSHA}}})
	iso := storeFile(t, isoRepositories, isoFiles, isoImage(30))
	addROM(t, isoRepositories, iso, "psx", "Game.iso")
	if got := verification(t, isoRepositories, isoVerifier, iso.ID); got.Status != datdomain.StatusUnknown {
		t.Fatalf("psx iso = %+v", got)
	}
	cso := storeFile(t, isoRepositories, isoFiles, []byte("CISO compressed"))
	addROM(t, isoRepositories, cso, "psp", "Portable (USA).cso")
	if got := verification(t, isoRepositories, isoVerifier, cso.ID); got.Status != datdomain.StatusUnsupported {
		t.Fatalf("cso = %+v", got)
	}
}

// indexDisc reads a stored disc image's tracks, as the upload of one does.
func indexDisc(t *testing.T, repositories *persistence.Repositories, files *storage.Filesystem, file romdomain.ROMFile) {
	t.Helper()
	service := discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), nil)
	if err := service.Index(context.Background(), file, "Game"); err != nil {
		t.Fatal(err)
	}
}

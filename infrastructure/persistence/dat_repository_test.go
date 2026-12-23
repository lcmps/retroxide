package persistence

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	appdat "github.com/lcmps/retroxide/application/dat"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

func datSHA(n int) string { return fmt.Sprintf("%040x", n) }
func datCRC(n int) string { return fmt.Sprintf("%08x", n) }

// importDAT stores a DAT of games for platform, each with one file whose hashes derive from
// base+index, and activates it.
func importDAT(t *testing.T, ctx context.Context, repositories *Repositories, platform string, base, games int) appdat.File {
	t.Helper()
	file, err := repositories.CreateDATFile(ctx, appdat.File{Platform: platform, Source: datdomain.SourceLibretro, Kind: datdomain.KindNoIntro, SHA256: strings.Repeat("a", 64), Tracks: datdomain.TracksAll})
	if err != nil {
		t.Fatal(err)
	}
	if err := repositories.StartDATImport(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	batch := make([]appdat.ImportGame, 0, games)
	for index := range games {
		name := fmt.Sprintf("Game %d (USA)", base+index)
		entries := []datdomain.Entry{{Name: name + ".bin", Size: int64(1000 + index), CRC32: datCRC(base + index), SHA1: datSHA(base + index)}}
		batch = append(batch, appdat.ImportGame{Game: datdomain.NewGame(name, "", "", entries), Entries: entries})
	}
	if err := repositories.AppendDATGames(ctx, file.ID, batch); err != nil {
		t.Fatal(err)
	}
	file.Name, file.Version, file.Games, file.Entries = platform+" DAT", fmt.Sprint(base), games, games
	if err := repositories.ActivateDATFile(ctx, file); err != nil {
		t.Fatal(err)
	}
	return file
}

// deleteRetired deletes retired and failed DATs' rows until none are left, limit at a time.
func deleteRetired(t *testing.T, ctx context.Context, repositories *Repositories, limit int) {
	t.Helper()
	for range 1000 {
		deleted, err := repositories.DeleteRetiredDATRows(ctx, limit)
		if err != nil {
			t.Fatal(err)
		}
		if deleted == 0 {
			return
		}
	}
	t.Fatal("deleting retired DAT rows never finished")
}

func activeDATs(t *testing.T, repositories *Repositories, platform string) []int64 {
	t.Helper()
	var ids []int64
	if err := repositories.DB.Model(&DATFileModel{}).Where("platform = ? AND state = ?", platform, "active").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

func exerciseDATRepository(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	platform := prefix + "nes"
	first := importDAT(t, ctx, repositories, platform, 0, 3)
	active, err := repositories.ActiveDAT(ctx, platform)
	if err != nil || active == nil || active.ID != first.ID || active.Games != 3 || active.ImportedAt == nil || active.State != datdomain.StateActive {
		t.Fatalf("active = %+v, %v", active, err)
	}

	// A game stored earlier in the same import takes more files without a second row.
	discFiles := []datdomain.Entry{
		{Name: "Disc Game (USA) (Disc 2).cue", SHA1: datSHA(900), CRC32: datCRC(900)},
		{Name: "Disc Game (USA) (Disc 2) (Track 1).bin", SHA1: datSHA(901), CRC32: datCRC(901), Size: 5, Bad: true},
	}
	more := []appdat.ImportGame{{Game: datdomain.NewGame("Disc Game (USA) (Disc 2)", "", "Europe, USA", discFiles), Entries: discFiles[:1]}}
	pending, err := repositories.CreateDATFile(ctx, appdat.File{Platform: prefix + "psx", Source: datdomain.SourceUpload, Kind: datdomain.KindRedump, SHA256: "b", Tracks: datdomain.TracksAll, CreatedBy: "usr_1"})
	if err != nil {
		t.Fatal(err)
	}
	if next, err := repositories.NextPendingDAT(ctx); err != nil || next == nil || next.ID != pending.ID || next.CreatedBy != "usr_1" {
		t.Fatalf("next pending = %+v, %v", next, err)
	}
	if err := repositories.StartDATImport(ctx, pending.ID); err != nil {
		t.Fatal(err)
	}
	if err := repositories.AppendDATGames(ctx, pending.ID, more); err != nil || more[0].ID == 0 {
		t.Fatalf("game id = %d, %v", more[0].ID, err)
	}
	more[0].Entries = discFiles[1:]
	// The game is listed again with a serial, which it may repeat.
	more[0].Game.Serials = []string{"SLES00001", "SLES00001"}
	if err := repositories.AppendDATGames(ctx, pending.ID, more); err != nil {
		t.Fatal(err)
	}
	pending.Games, pending.Entries = 1, 2
	if err := repositories.ActivateDATFile(ctx, pending); err != nil {
		t.Fatal(err)
	}
	matches, err := repositories.FindEntriesBySHA1(ctx, pending.ID, []string{strings.ToUpper(datSHA(901)), ""})
	if err != nil || len(matches) != 1 || matches[0].GameName != "Disc Game (USA) (Disc 2)" || matches[0].Disc != 2 || !matches[0].Entry.Bad ||
		!slices.Equal(matches[0].GameFlags, []datdomain.Flag{datdomain.FlagBad}) {
		t.Fatalf("sha1 matches = %+v, %v", matches, err)
	}
	entries, err := repositories.GameEntries(ctx, matches[0].GameID)
	if err != nil || len(entries) != 2 || entries[0].Name != "Disc Game (USA) (Disc 2).cue" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if games, err := repositories.FindGamesBySerial(ctx, pending.ID, "SLES00001"); err != nil || len(games) != 1 || games[0].GameID != matches[0].GameID || games[0].Disc != 2 {
		t.Fatalf("games by serial = %+v, %v", games, err)
	}
	if games, err := repositories.FindGamesBySerial(ctx, first.ID, "SLES00001"); err != nil || len(games) != 0 {
		t.Fatalf("another DAT's games by serial = %+v, %v", games, err)
	}
	var regions string
	repositories.DB.Model(&DATGameModel{}).Where("id = ?", matches[0].GameID).Pluck("regions", &regions)
	if regions != ",Europe,USA," {
		t.Fatalf("regions = %q", regions)
	}
	if matches, err := repositories.FindEntriesByCRC(ctx, first.ID, datCRC(1), 1001); err != nil || len(matches) != 1 || matches[0].GameName != "Game 1 (USA)" {
		t.Fatalf("crc matches = %+v, %v", matches, err)
	}
	if matches, err := repositories.FindEntriesByCRC(ctx, first.ID, datCRC(1), 1002); err != nil || len(matches) != 0 {
		t.Fatalf("crc with the wrong size = %+v, %v", matches, err)
	}

	// A second import retires the first; deleting retired rows leaves the active DAT whole.
	second := importDAT(t, ctx, repositories, platform, 100, 2)
	if ids := activeDATs(t, repositories, platform); !slices.Equal(ids, []int64{second.ID}) {
		t.Fatalf("active after the swap = %v", ids)
	}
	deleteRetired(t, ctx, repositories, 2)
	if matches, _ := repositories.FindEntriesBySHA1(ctx, first.ID, []string{datSHA(1)}); len(matches) != 0 {
		t.Fatalf("retired DAT rows remain: %+v", matches)
	}
	if matches, _ := repositories.FindEntriesBySHA1(ctx, second.ID, []string{datSHA(101)}); len(matches) != 1 {
		t.Fatalf("the active DAT lost rows: %+v", matches)
	}
	if gone, _ := repositories.FindDATFile(ctx, first.ID); gone != nil {
		t.Fatalf("retired DAT kept: %+v", gone)
	}
	files, err := repositories.ListDATFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine []string
	for _, file := range files {
		if strings.HasPrefix(file.Platform, prefix) {
			mine = append(mine, file.Platform)
		}
	}
	if !slices.Equal(mine, []string{platform, prefix + "psx"}) {
		t.Fatalf("listed = %v", mine)
	}
}

func TestDATRepository(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseDATRepository(t, ctx, repositories, "t")
}

func TestImportSwapIsAtomic(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	old := importDAT(t, ctx, repositories, "gb", 0, 2)
	next, err := repositories.CreateDATFile(ctx, appdat.File{Platform: "gb", Source: datdomain.SourceLibretro, Kind: datdomain.KindNoIntro, SHA256: "c", Tracks: datdomain.TracksAll})
	if err != nil {
		t.Fatal(err)
	}
	if err := repositories.StartDATImport(ctx, next.ID); err != nil {
		t.Fatal(err)
	}
	datActivateHook = func() error { return errors.New("power cut") }
	err = repositories.ActivateDATFile(ctx, next)
	datActivateHook = nil
	if err == nil {
		t.Fatal("the swap did not fail")
	}
	if ids := activeDATs(t, repositories, "gb"); !slices.Equal(ids, []int64{old.ID}) {
		t.Fatalf("after a failed swap, active = %v; want only %d", ids, old.ID)
	}
	if err := repositories.ActivateDATFile(ctx, next); err != nil {
		t.Fatal(err)
	}
	if ids := activeDATs(t, repositories, "gb"); !slices.Equal(ids, []int64{next.ID}) {
		t.Fatalf("after the swap, active = %v", ids)
	}
	// A DAT no longer importing cannot be activated twice.
	if err := repositories.ActivateDATFile(ctx, old); err == nil {
		t.Fatal("a retired DAT was activated again")
	}
}

func TestStartupCleansHalfImports(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	active := importDAT(t, ctx, repositories, "nes", 0, 1)
	importing, _ := repositories.CreateDATFile(ctx, appdat.File{Platform: "nes", Source: datdomain.SourceLibretro, SHA256: "d", Tracks: datdomain.TracksAll})
	if err := repositories.StartDATImport(ctx, importing.ID); err != nil {
		t.Fatal(err)
	}
	if err := repositories.AppendDATGames(ctx, importing.ID, []appdat.ImportGame{{Game: datdomain.NewGame("Half (USA)", "", "", nil), Entries: []datdomain.Entry{{Name: "x", SHA1: datSHA(7)}}}}); err != nil {
		t.Fatal(err)
	}
	waiting, _ := repositories.CreateDATFile(ctx, appdat.File{Platform: "gb", Source: datdomain.SourceUpload, SHA256: "e", Tracks: datdomain.TracksAll})
	cleaned, err := repositories.CleanHalfImports(ctx)
	if err != nil || cleaned != 1 {
		t.Fatalf("cleaned %d, %v", cleaned, err)
	}
	if half, _ := repositories.FindDATFile(ctx, importing.ID); half == nil || half.State != datdomain.StateFailed || half.Error == "" {
		t.Fatalf("half import = %+v", half)
	}
	// An upload that had not started yet is still imported after the restart.
	if upload, _ := repositories.FindDATFile(ctx, waiting.ID); upload == nil || upload.State != datdomain.StatePending {
		t.Fatalf("waiting upload = %+v", upload)
	}
	deleteRetired(t, ctx, repositories, 100)
	if matches, _ := repositories.FindEntriesBySHA1(ctx, importing.ID, []string{datSHA(7)}); len(matches) != 0 {
		t.Fatalf("half-imported rows remain: %+v", matches)
	}
	if ids := activeDATs(t, repositories, "nes"); !slices.Equal(ids, []int64{active.ID}) {
		t.Fatalf("active = %v", ids)
	}
	// The failed DAT keeps its reason until a later DAT for the platform imports.
	if half, _ := repositories.FindDATFile(ctx, importing.ID); half == nil {
		t.Fatal("the failed DAT was forgotten before its platform imported another")
	}
	importDAT(t, ctx, repositories, "nes", 50, 1)
	deleteRetired(t, ctx, repositories, 100)
	if half, _ := repositories.FindDATFile(ctx, importing.ID); half != nil {
		t.Fatalf("the failed DAT outlived a newer import: %+v", half)
	}
}

func TestVerificationStorage(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	cart := validROMFile("rf-cart", "cart")
	disc := validROMFile("rf-disc", "disc")
	orphan := validROMFile("rf-orphan", "bios")
	for _, file := range []romdomain.ROMFile{cart, disc, orphan} {
		if _, err := repositories.UpsertROMFile(ctx, file); err != nil {
			t.Fatal(err)
		}
	}
	if err := repositories.SaveDisc(ctx, disc.ID, romdomain.FormatTracks, nil, []romdomain.DiscTrack{
		{Number: 2, Mode: "AUDIO", SectorBytes: 2352, Size: 20, Hash: disc.Hash, Filename: "Track 2.bin"},
		{Number: 1, Mode: "MODE2/2352", SectorBytes: 2352, Size: 10, Hash: cart.Hash, Filename: "Track 1.bin"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, rom := range []romdomain.ROM{
		{ID: "rom-cart", ROMFileID: cart.ID, UploaderID: "user-1", Identity: romdomain.ROMIdentity{Title: "Cart", Platform: "NES", IdentifiedBy: "test"}},
		{ID: "rom-disc", ROMFileID: disc.ID, UploaderID: "user-1", Identity: romdomain.ROMIdentity{Title: "Disc", Platform: "psx", IdentifiedBy: "test"}},
	} {
		if err := repositories.SaveROM(ctx, rom); err != nil {
			t.Fatal(err)
		}
	}
	if file, err := repositories.VerifiableFile(ctx, orphan.ID); err != nil || file != nil {
		t.Fatalf("a file without a ROM = %+v, %v", file, err)
	}
	file, err := repositories.VerifiableFile(ctx, disc.ID)
	if err != nil || file == nil || file.Platform != "psx" || file.ROMID != "rom-disc" || len(file.Tracks) != 2 || file.Tracks[0].Number != 1 ||
		file.Tracks[0].SHA1 != cart.Hash.SHA1 || file.Status != "" {
		t.Fatalf("disc = %+v, %v", file, err)
	}
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	if err := repositories.SaveVerification(ctx, appdat.Verification{
		ROMFileID: cart.ID, Status: datdomain.StatusVerified, Game: "Cart (USA)", Flags: []datdomain.Flag{datdomain.FlagUnlicensed},
		DATFileID: 4, At: at, HeaderlessSHA1: datSHA(3), HeaderlessCRC32: datCRC(3),
	}); err != nil {
		t.Fatal(err)
	}
	file, err = repositories.VerifiableFile(ctx, cart.ID)
	if err != nil || file.Platform != "nes" || file.Status != datdomain.StatusVerified || file.Game != "Cart (USA)" ||
		!slices.Equal(file.Flags, []datdomain.Flag{datdomain.FlagUnlicensed}) || file.HeaderlessSHA1 != datSHA(3) || file.HeaderlessCRC32 != datCRC(3) {
		t.Fatalf("cart = %+v, %v", file, err)
	}
	// A later result without headerless hashes keeps the ones stored, and clears the game.
	if err := repositories.SaveVerification(ctx, appdat.Verification{ROMFileID: cart.ID, Status: datdomain.StatusUnknown, At: at}); err != nil {
		t.Fatal(err)
	}
	if file, _ = repositories.VerifiableFile(ctx, cart.ID); file.Game != "" || file.Flags != nil || file.HeaderlessSHA1 != datSHA(3) {
		t.Fatalf("cart after unknown = %+v", file)
	}
	if ids, err := repositories.ROMFilesForPlatform(ctx, "nes", "", 10); err != nil || !slices.Equal(ids, []string{cart.ID}) {
		t.Fatalf("nes files = %v, %v", ids, err)
	}
	if ids, err := repositories.ROMFilesForPlatform(ctx, "psx", disc.ID, 10); err != nil || len(ids) != 0 {
		t.Fatalf("psx files after the last = %v, %v", ids, err)
	}
	if platforms, err := repositories.PlatformsInUse(ctx); err != nil || !slices.Equal(platforms, []string{"nes", "psx"}) {
		t.Fatalf("platforms = %v, %v", platforms, err)
	}
}

// BenchmarkImport stores a 200,000-entry DAT in batches of 5,000 games, as the importer does.
func BenchmarkImport(b *testing.B) {
	for range b.N {
		db, err := OpenDatabase(context.Background(), "sqlite", b.TempDir()+"/bench.sqlite3", "")
		if err != nil {
			b.Fatal(err)
		}
		repositories, ctx := NewRepositories(db), context.Background()
		start := time.Now()
		file, err := repositories.CreateDATFile(ctx, appdat.File{Platform: "nes", Source: datdomain.SourceLibretro, SHA256: "f", Tracks: datdomain.TracksAll})
		if err != nil {
			b.Fatal(err)
		}
		const total, batchSize = 200_000, 5_000
		for start := 0; start < total; start += batchSize {
			batch := make([]appdat.ImportGame, 0, batchSize)
			for index := start; index < start+batchSize; index++ {
				name := fmt.Sprintf("Game %06d (USA) (Proto)", index)
				entries := []datdomain.Entry{{Name: name + ".nes", Size: int64(index), CRC32: datCRC(index), MD5: fmt.Sprintf("%032x", index), SHA1: datSHA(index)}}
				batch = append(batch, appdat.ImportGame{Game: datdomain.NewGame(name, "", "", entries), Entries: entries})
			}
			if err := repositories.AppendDATGames(ctx, file.ID, batch); err != nil {
				b.Fatal(err)
			}
		}
		if err := repositories.ActivateDATFile(ctx, file); err != nil {
			b.Fatal(err)
		}
		b.ReportMetric(time.Since(start).Seconds(), "s/import")
		if os.Getenv("DAT_BENCH_LIMIT") != "" && time.Since(start) > 30*time.Second {
			b.Fatalf("importing took %v, over 30s", time.Since(start))
		}
		sqlDB, _ := db.DB()
		sqlDB.Close()
	}
}

func TestDATGameNamesDifferingOnlyInCase(t *testing.T) {
	repositories, ctx := openTestRepositories(t)
	exerciseDATNamesDifferingInCase(t, ctx, repositories, "case")
}

// exerciseDATNamesDifferingInCase imports a DAT whose game names differ only in case, as
// libretro's PlayStation 3 one has, and checks they stay two games that a verified file owns
// one of, on a platform named by prefix so it can run against a shared MySQL database too.
func exerciseDATNamesDifferingInCase(t *testing.T, ctx context.Context, repositories *Repositories, prefix string) {
	t.Helper()
	platform := strings.ToLower(prefix) + "ps3"
	file, err := repositories.CreateDATFile(ctx, appdat.File{Platform: platform, Source: datdomain.SourceLibretro, Kind: datdomain.KindRedump, SHA256: strings.Repeat("c", 64), Tracks: datdomain.TracksFirst})
	if err != nil {
		t.Fatal(err)
	}
	if err := repositories.StartDATImport(ctx, file.ID); err != nil {
		t.Fatal(err)
	}
	var batch []appdat.ImportGame
	for index, name := range []string{"Army Of Two (Asia)", "Army of Two (Asia)"} {
		entries := []datdomain.Entry{{Name: name + ".iso", Size: int64(10 + index), CRC32: datCRC(9000 + index), SHA1: datSHA(9000 + index)}}
		batch = append(batch, appdat.ImportGame{Game: datdomain.NewGame(name, "", "", entries), Entries: entries})
	}
	if err := repositories.AppendDATGames(ctx, file.ID, batch); err != nil {
		t.Fatalf("names differing only in case: %v", err)
	}
	file.Name, file.Version, file.Games, file.Entries = "PS3", "1", 2, 2
	if err := repositories.ActivateDATFile(ctx, file); err != nil {
		t.Fatal(err)
	}

	owned := seedDiscFile(t, repositories, ctx, prefix+"-army", 10)
	if err := repositories.SaveROM(ctx, romdomain.ROM{ID: prefix + "-army-rom", ROMFileID: owned.ID, UploaderID: "u", Identity: romdomain.ROMIdentity{Title: "Army of Two", Platform: platform, IdentifiedBy: "dat", Confidence: 95}}); err != nil {
		t.Fatal(err)
	}
	if err := repositories.DB.Exec("UPDATE rom_file SET dat_status = 'verified', dat_game = ? WHERE id = ?", "Army of Two (Asia)", owned.ID).Error; err != nil {
		t.Fatal(err)
	}
	owns, total, err := repositories.Completeness(ctx, file.ID, platform, nil, appdat.GameFilter{})
	if err != nil || owns != 1 || total != 2 {
		t.Fatalf("completeness = %d of %d titles, %v; want 1 of 2", owns, total, err)
	}
	titles, err := repositories.MissingTitles(ctx, file.ID, platform, nil, appdat.GameFilter{}, "", 10)
	if err != nil || len(titles) != 1 {
		t.Fatalf("missing = %+v, %v", titles, err)
	}
}

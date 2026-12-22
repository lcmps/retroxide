package factory

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	chdman "github.com/lcmps/chdman-go"

	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
	"github.com/lcmps/retroxide/infrastructure/chd"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	romhash "github.com/lcmps/retroxide/infrastructure/hash"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

const chdFixtures = "../infrastructure/chd/testdata"

// discTracks rebuilds the fixture disc's track files from its CHD, as the files a person
// would upload.
func discTracks(t *testing.T) (map[string][]byte, string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(chdFixtures, "chd", "cd-cdlz.chd"))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := chd.Open(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	disc, err := reader.Disc()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, track := range disc.Tracks {
		var data bytes.Buffer
		if _, err := reader.ExtractTrack(context.Background(), track, 1, &data); err != nil {
			t.Fatal(err)
		}
		files[disc.TrackFileName("Game", track)] = data.Bytes()
	}
	return files, disc.Sheet("Game")
}

func zipHashes(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]string{}
	for _, file := range reader.File {
		entry, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(entry)
		sum := sha1.Sum(data)
		hashes[file.Name] = hex.EncodeToString(sum[:])
	}
	return hashes
}

// TestDiscsAcrossForms follows a disc through upload as CUE/BIN, duplicate detection against
// the same disc as a CHD, download as tracks, and compression to CHD.
func TestDiscsAcrossForms(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	var compressor discs.Compressor = discimage.NewCompressor()
	service := discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), compressor)

	tracks, sheet := discTracks(t)
	var parts []discs.Part
	for name, data := range tracks {
		hash, _ := romhash.New().Hash(data)
		key, err := files.Write(ctx, hash.SHA256, data)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, discs.Part{Name: name, StoragePath: key, Size: int64(len(data)), Hash: hash})
	}
	romFile, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	if romFile.Format != romdomain.FormatTracks || romFile.DiscIdentity == nil {
		t.Fatalf("assembled file = %+v", romFile)
	}
	stored, err := repositories.FindDiscTracks(ctx, romFile.ID)
	if err != nil || len(stored) != 4 || stored[1].Mode != "AUDIO" || !stored[1].PregapStored {
		t.Fatalf("stored tracks = %+v, %v", stored, err)
	}

	// The same disc as a CHD is the same disc. This one fails its own check, so it does not
	// take the tracks' place (see TestAnUploadedCHDReplacesTheDiscsTracks), and they are
	// compressed below.
	content, _ := os.ReadFile(filepath.Join(chdFixtures, "chd", "cd-cdzl.chd"))
	content = damageHash(content)
	chdHash, _ := romhash.New().Hash(content)
	chdKey, err := files.Write(ctx, chdHash.SHA256, content)
	if err != nil {
		t.Fatal(err)
	}
	chdFile, err := repositories.UpsertROMFile(ctx, romdomain.ROMFile{ID: "rf_" + chdHash.SHA256, Hash: chdHash, Size: uint64(len(content)), StoragePath: chdKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Index(ctx, chdFile, "Game"); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Fatalf("indexing the same disc as a CHD = %v, want rom already exists", err)
	}
	// Uploading the CUE/BIN set again is refused too.
	if _, err := service.Assemble(ctx, "Game.cue", sheet, parts, false); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Fatalf("assembling the disc again = %v, want rom already exists", err)
	}

	want := map[string]string{}
	for name, data := range tracks {
		sum := sha1.Sum(data)
		want[name] = hex.EncodeToString(sum[:])
	}
	checkArchive := func(label string) {
		t.Helper()
		current, err := repositories.FindROMFileByID(ctx, romFile.ID)
		if err != nil {
			t.Fatal(err)
		}
		var archive bytes.Buffer
		if err := service.Archive(ctx, *current, "Game", &archive); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		hashes := zipHashes(t, archive.Bytes())
		for name, sum := range want {
			if hashes[name] != sum {
				t.Errorf("%s: %s = %s, want %s", label, name, hashes[name], sum)
			}
		}
		if _, ok := hashes["Game.cue"]; !ok {
			t.Errorf("%s: archive lacks the sheet: %v", label, hashes)
		}
	}
	checkArchive("tracks")

	compressed, err := service.CompressPending(ctx)
	if err != nil || compressed != 1 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	after, _ := repositories.FindROMFileByID(ctx, romFile.ID)
	if after.Format != romdomain.FormatCHD || after.StoragePath == romFile.StoragePath || *after.DiscIdentity != *romFile.DiscIdentity {
		t.Fatalf("compressed file = %+v", after)
	}
	head, err := files.Read(ctx, after.StoragePath)
	if err != nil || !strings.HasPrefix(string(head), "MComprHD") {
		t.Fatalf("stored content is not a CHD: %v", err)
	}
	if left, _ := repositories.FindDiscTracks(ctx, romFile.ID); left[0].StoragePath != nil {
		t.Fatal("tracks still point at their separate files")
	}
	checkArchive("chd")
}

func TestSingleFileDiscsAreSplitIntoTracks(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	service := discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), nil)

	tracks, _ := discTracks(t)
	// One file holding all four tracks, with the pregaps where their INDEX 00 says.
	var single bytes.Buffer
	var offsets [4]int
	for number := 1; number <= 4; number++ {
		offsets[number-1] = single.Len() / 2352
		single.Write(tracks[fmt.Sprintf("Game (Track %d).bin", number)])
	}
	sheet := fmt.Sprintf(`FILE "Game.bin" BINARY
  TRACK 01 MODE1/2352
    INDEX 01 %s
  TRACK 02 AUDIO
    INDEX 00 %s
    INDEX 01 %s
  TRACK 03 MODE2/2352
    INDEX 01 %s
  TRACK 04 AUDIO
    INDEX 00 %s
    INDEX 01 %s
`, msfOf(offsets[0]), msfOf(offsets[1]), msfOf(offsets[1]+30), msfOf(offsets[2]), msfOf(offsets[3]), msfOf(offsets[3]+30))
	hash, _ := romhash.New().Hash(single.Bytes())
	key, err := files.Write(ctx, hash.SHA256, single.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	romFile, err := service.Assemble(ctx, "Game.cue", sheet, []discs.Part{{Name: "Game.bin", StoragePath: key, Size: int64(single.Len()), Hash: hash}}, false)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repositories.FindDiscTracks(ctx, romFile.ID)
	if err != nil || len(stored) != 4 {
		t.Fatalf("tracks = %+v, %v", stored, err)
	}
	for _, track := range stored {
		name := fmt.Sprintf("Game (Track %d).bin", track.Number)
		sum := sha1.Sum(tracks[name])
		if track.Hash.SHA1 != hex.EncodeToString(sum[:]) || track.Filename != "Game.bin" {
			t.Errorf("track %d = %s %s, want %s split exactly, from Game.bin", track.Number, track.Filename, track.Hash.SHA1, name)
		}
	}
	// Downloading gives back exactly what was uploaded: the sheet and the single file.
	var archive bytes.Buffer
	if err := service.Archive(ctx, romFile, "Game", &archive); err != nil {
		t.Fatal(err)
	}
	reader, _ := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if len(reader.File) != 2 {
		t.Fatalf("archive holds %d files, want the sheet and Game.bin", len(reader.File))
	}
	entry, _ := reader.Open("Game.cue")
	written, _ := io.ReadAll(entry)
	if string(written) != sheet {
		t.Errorf("sheet:\n%s\nwant the uploaded one:\n%s", written, sheet)
	}
	entry, _ = reader.Open("Game.bin")
	joined, _ := io.ReadAll(entry)
	if !bytes.Equal(joined, single.Bytes()) {
		t.Error("Game.bin is not the uploaded file")
	}
}

func msfOf(frames int) string {
	return fmt.Sprintf("%02d:%02d:%02d", frames/4500, frames/75%60, frames%75)
}

func TestFilesStoredBeforeDiscsAreInspected(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	service := discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), nil)

	store := func(content []byte) romdomain.ROMFile {
		hash, _ := romhash.New().Hash(content)
		key, err := files.Write(ctx, hash.SHA256, content)
		if err != nil {
			t.Fatal(err)
		}
		file, err := repositories.UpsertROMFile(ctx, romdomain.ROMFile{ID: "rf_" + hash.SHA256, Hash: hash, Size: uint64(len(content)), StoragePath: key, Format: romdomain.FormatPending})
		if err != nil {
			t.Fatal(err)
		}
		return file
	}
	chdContent, _ := os.ReadFile(filepath.Join(chdFixtures, "chd", "cd-cdzs.chd"))
	disc := store(chdContent)
	cartridge := store([]byte("a cartridge ROM"))
	if indexed, err := service.IndexPending(ctx); err != nil || indexed != 2 {
		t.Fatalf("IndexPending() = %d, %v", indexed, err)
	}
	if found, _ := repositories.FindROMFileByID(ctx, disc.ID); found.Format != romdomain.FormatCHD || found.DiscIdentity == nil {
		t.Fatalf("stored CHD = %+v, want indexed", found)
	}
	if tracks, _ := repositories.FindDiscTracks(ctx, disc.ID); len(tracks) != 4 {
		t.Fatalf("stored CHD has %d tracks, want 4", len(tracks))
	}
	if found, _ := repositories.FindROMFileByID(ctx, cartridge.ID); found.Format != romdomain.FormatFile {
		t.Fatalf("cartridge = %+v, want a plain file", found)
	}
	if indexed, _ := service.IndexPending(ctx); indexed != 0 {
		t.Fatal("files were inspected twice")
	}
}

func TestSingleTrackDataDiscsDownloadAsISO(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	service := discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), nil)

	tracks, _ := discTracks(t)
	data := tracks["Game (Track 1).bin"] // the fixture's MODE1/2352 track
	hash, _ := romhash.New().Hash(data)
	key, err := files.Write(ctx, hash.SHA256, data)
	if err != nil {
		t.Fatal(err)
	}
	romFile, err := service.Assemble(ctx, "Data.cue", "FILE \"Data.bin\" BINARY\n  TRACK 01 MODE1/2352\n    INDEX 01 00:00:00\n",
		[]discs.Part{{Name: "Data.bin", StoragePath: key, Size: int64(len(data)), Hash: hash}}, false)
	if err != nil {
		t.Fatal(err)
	}
	var iso bytes.Buffer
	if err := service.ISO(ctx, romFile, &iso); err != nil {
		t.Fatal(err)
	}
	if iso.Len() != len(data)/2352*2048 {
		t.Fatalf("ISO is %d bytes, want %d", iso.Len(), len(data)/2352*2048)
	}
	for sector := 0; sector < len(data)/2352; sector++ {
		if !bytes.Equal(iso.Bytes()[sector*2048:(sector+1)*2048], data[sector*2352+16:sector*2352+2064]) {
			t.Fatalf("sector %d's user data differs", sector)
		}
	}

	// A disc with audio tracks would lose them: no ISO.
	all, sheet := discTracks(t)
	var parts []discs.Part
	for name, content := range all {
		hash, _ := romhash.New().Hash(content)
		key, _ := files.Write(ctx, hash.SHA256, content)
		parts = append(parts, discs.Part{Name: name, StoragePath: key, Size: int64(len(content)), Hash: hash})
	}
	mixed, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ISO(ctx, mixed, io.Discard); !fault.IsCode(err, fault.CodeValidation) {
		t.Fatalf("ISO of a mixed-mode disc = %v, want refused", err)
	}
}

// discFixture stores a fixture CHD's tracks as the files a person would upload.
func discFixture(t *testing.T, files *storage.Filesystem, chdName, base string) (string, []discs.Part) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(chdFixtures, "chd", chdName))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := chd.Open(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	disc, err := reader.Disc()
	if err != nil {
		t.Fatal(err)
	}
	var parts []discs.Part
	for _, track := range disc.Tracks {
		var data bytes.Buffer
		if _, err := reader.ExtractTrack(context.Background(), track, 1, &data); err != nil {
			t.Fatal(err)
		}
		hash, _ := romhash.New().Hash(data.Bytes())
		key, err := files.Write(context.Background(), hash.SHA256, data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, discs.Part{Name: disc.TrackFileName(base, track), StoragePath: key, Size: int64(data.Len()), Hash: hash})
	}
	return disc.Sheet(base), parts
}

func compressionFixture(t *testing.T, compressor discs.Compressor) (*discs.Service, *persistence.Repositories, *storage.Filesystem) {
	t.Helper()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(context.Background(), "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	return discs.NewService(repositories, files, romhash.New(), discimage.NewImages(romhash.New()), compressor), repositories, files
}

func checkStillTracks(t *testing.T, service *discs.Service, repositories *persistence.Repositories, id, sheetName string, parts []discs.Part) {
	t.Helper()
	ctx := context.Background()
	file, err := repositories.FindROMFileByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if file.Format != romdomain.FormatTracks {
		t.Fatalf("format = %s, want the disc still kept as tracks", file.Format)
	}
	var archive bytes.Buffer
	if err := service.Archive(ctx, *file, strings.TrimSuffix(sheetName, filepath.Ext(sheetName)), &archive); err != nil {
		t.Fatal(err)
	}
	hashes := zipHashes(t, archive.Bytes())
	if _, ok := hashes[sheetName]; !ok {
		t.Errorf("archive lacks %s: %v", sheetName, hashes)
	}
	for _, part := range parts {
		if hashes[part.Name] != part.Hash.SHA1 {
			t.Errorf("%s = %s, want %s", part.Name, hashes[part.Name], part.Hash.SHA1)
		}
	}
}

func TestGDIDiscsStayAsTracks(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "gd.chd", "Disc")
	// Ticking "Compress" must not lose the upload.
	file, err := service.Assemble(ctx, "Disc.gdi", sheet, parts, true)
	if err != nil {
		t.Fatalf("Assemble() = %v", err)
	}
	if file.Format != romdomain.FormatTracks || file.CompressRequested {
		t.Fatalf("assembled = format %s, requested %v", file.Format, file.CompressRequested)
	}
	if service.CanCompressFile(ctx, file) {
		t.Error("a GDI disc is offered for compression")
	}
	if err := service.RequestCompression(ctx, file); !fault.IsCode(err, fault.CodeValidation) {
		t.Errorf("RequestCompression() = %v, want a validation error", err)
	}
	checkStillTracks(t, service, repositories, file.ID, "Disc.gdi", parts)
}

// A request made while chdman could still compress GDI discs must not retry forever.
func TestGDIRequestedBeforeUpgradeIsDropped(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "gd.chd", "Disc")
	file, err := service.Assemble(ctx, "Disc.gdi", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repositories.SetCompressRequested(ctx, file.ID, true); err != nil {
		t.Fatal(err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 0 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	after, _ := repositories.FindROMFileByID(ctx, file.ID)
	if after.CompressRequested {
		t.Error("the request is still pending")
	}
	checkStillTracks(t, service, repositories, file.ID, "Disc.gdi", parts)
}

func TestOnlyCueDiscsKeptAsTracksCanCompress(t *testing.T) {
	ctx := context.Background()
	service, _, files := compressionFixture(t, discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(ctx, "Game.cue", sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	if !service.CanCompressFile(ctx, file) {
		t.Error("a CUE disc kept as tracks is not offered for compression")
	}
	compressed := file
	compressed.Format = romdomain.FormatCHD
	plain := file
	plain.Format = romdomain.FormatFile
	if service.CanCompressFile(ctx, compressed) || service.CanCompressFile(ctx, plain) {
		t.Error("a CHD or a plain file is offered for compression")
	}
	// A missing sheet is a reason not to offer it, not a reason to fail the ROM page.
	lost := file
	missing := "no-such-sheet"
	lost.SheetPath = &missing
	if service.CanCompressFile(ctx, lost) {
		t.Error("a disc whose sheet cannot be read is offered for compression")
	}
}

type compressorFunc func(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) error

func (compress compressorFunc) Compress(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) error {
	return compress(ctx, sheetPath, output, progress)
}

func TestCompressionFailureKeepsDisc(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, compressorFunc(func(context.Context, string, string, func(uint64, uint64)) error {
		return fmt.Errorf("broken")
	}))
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 0 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	after, _ := repositories.FindROMFileByID(ctx, file.ID)
	if after.CompressRequested {
		t.Error("the failed request is still pending")
	}
	checkStillTracks(t, service, repositories, file.ID, "Game.cue", parts)
}

// Stopping the server mid-compression keeps the request, so it resumes after the restart.
func TestCompressionCancelledKeepsRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service, repositories, files := compressionFixture(t, compressorFunc(func(ctx context.Context, _, _ string, _ func(uint64, uint64)) error {
		cancel()
		return ctx.Err()
	}))
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(context.Background(), "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompressPending(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("CompressPending() = %v, want context.Canceled", err)
	}
	after, _ := repositories.FindROMFileByID(context.Background(), file.ID)
	if !after.CompressRequested {
		t.Error("the request was dropped by stopping the server")
	}
	checkStillTracks(t, service, repositories, file.ID, "Game.cue", parts)
}

// Redump's Dreamcast sheets are CUE files, but their REM lines mark a GD-ROM's two areas. The
// compressor would make a plain CD CHD of them, without that layout.
func TestDreamcastCueSheetsStayAsTracks(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	lines := strings.SplitAfterN(sheet, "\n", 4)
	sheet = "REM SINGLE-DENSITY AREA\n" + lines[0] + lines[1] + lines[2] + "rem high-density area\r\n" + lines[3]
	file, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatalf("Assemble() = %v", err)
	}
	if file.CompressRequested {
		t.Error("compression was requested for a Dreamcast sheet")
	}
	if service.CanCompressFile(ctx, file) {
		t.Error("a Dreamcast sheet is offered for compression")
	}
	// A request made before the upgrade is dropped, and the disc kept.
	if err := repositories.SetCompressRequested(ctx, file.ID, true); err != nil {
		t.Fatal(err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 0 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	checkStillTracks(t, service, repositories, file.ID, "Game.cue", parts)
}

// One high-density REM alone is not the layout, so an ordinary disc with a stray comment compresses.
func TestCueWithOneDensityCommentCanCompress(t *testing.T) {
	ctx := context.Background()
	service, _, files := compressionFixture(t, discimage.NewCompressor())
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(ctx, "Game.cue", "REM HIGH-DENSITY AREA\n"+sheet, parts, false)
	if err != nil {
		t.Fatal(err)
	}
	if !service.CanCompressFile(ctx, file) {
		t.Error("a sheet with one density comment is refused")
	}
}

// checkedImages sees the service's progress when the compressed disc is read back.
type checkedImages struct {
	discs.Images
	onInspect func()
}

func (images checkedImages) Inspect(ctx context.Context, content io.ReaderAt, size int64, base string) ([]romdomain.DiscTrack, bool, error) {
	images.onInspect()
	return images.Images.Inspect(ctx, content, size, base)
}

func TestCompressionProgressFollowsTheDisc(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := persistence.OpenDatabase(ctx, "sqlite", filepath.Join(directory, "db.sqlite3"), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	repositories := persistence.NewRepositories(database)
	files := storage.New(filepath.Join(directory, "storage"))
	var service *discs.Service
	var fileID string
	progressNow := func() (int, bool) { return service.CompressionProgress(fileID) }
	var reported []int
	var checking []int
	images := checkedImages{Images: discimage.NewImages(romhash.New()), onInspect: func() {
		percent, running := progressNow()
		if !running {
			t.Error("not running while reading the CHD back")
		}
		checking = append(checking, percent)
	}}
	compressor := compressorFunc(func(ctx context.Context, sheetPath, output string, progress func(done, total uint64)) error {
		if percent, running := progressNow(); !running || percent != 0 {
			t.Errorf("before the first report = %d, %v", percent, running)
		}
		for _, done := range []uint64{1, 50, 200} {
			progress(done, 200)
			percent, _ := progressNow()
			reported = append(reported, percent)
		}
		return discimage.NewCompressor().Compress(ctx, sheetPath, output, nil)
	})
	service = discs.NewService(repositories, files, romhash.New(), images, compressor)
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	fileID = file.ID
	if _, running := progressNow(); running {
		t.Error("a disc waiting its turn reports as running")
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 1 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	// 100 is kept for the check after compressing, so a full bar does not sit there unexplained.
	if fmt.Sprint(reported) != "[0 25 99]" {
		t.Errorf("reported = %v, want [0 25 99]", reported)
	}
	if fmt.Sprint(checking) != "[100]" {
		t.Errorf("while reading back = %v, want [100]", checking)
	}
	if _, running := progressNow(); running {
		t.Error("still running after finishing")
	}
}

func TestFailedCompressionStopsReportingProgress(t *testing.T) {
	ctx := context.Background()
	var service *discs.Service
	var other bool
	service, _, files := compressionFixture(t, compressorFunc(func(_ context.Context, _, _ string, progress func(done, total uint64)) error {
		progress(1, 2)
		_, other = service.CompressionProgress("some-other-disc")
		return fmt.Errorf("broken")
	}))
	sheet, parts := discFixture(t, files, "cd-cdlz.chd", "Game")
	file, err := service.Assemble(ctx, "Game.cue", sheet, parts, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompressPending(ctx); err != nil {
		t.Fatal(err)
	}
	if other {
		t.Error("another disc reports this disc's progress")
	}
	if _, running := service.CompressionProgress(file.ID); running {
		t.Error("a failed disc still reports progress")
	}
}

// isoImage builds a small ISO image: whole 2048-byte sectors, an ISO 9660 volume descriptor at
// sector 16, and varied data so compressing it has work to do.
func isoImage(sectors int) []byte {
	image := make([]byte, sectors*romdomain.ISOSectorBytes)
	for index := range image {
		image[index] = byte(index * 7 / 3)
	}
	for sector, kind := range []string{"\x01CD001\x01", "\xffCD001\x01", "\x00XXXXX"} {
		copy(image[(16+sector)*romdomain.ISOSectorBytes:], kind)
	}
	return image
}

// udfImage builds a small ISO image with a UDF bridge, as PlayStation 2 DVDs are mastered.
func udfImage(sectors int) []byte {
	image := isoImage(sectors)
	for sector, kind := range []string{"\x01CD001\x01", "\xffCD001\x01", "\x00BEA01\x01", "\x00NSR02\x01", "\x00TEA01\x01"} {
		copy(image[(16+sector)*romdomain.ISOSectorBytes:], kind)
	}
	return image
}

// storeFile records content as a file kept as uploaded, as an upload does.
func storeFile(t *testing.T, repositories *persistence.Repositories, files *storage.Filesystem, content []byte) romdomain.ROMFile {
	t.Helper()
	file := storeFileAt(t, repositories, files, content, "")
	file.ID = "rf_" + file.Hash.SHA256
	file, err := repositories.UpsertROMFile(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// storeISO records an ISO image as uploaded, and a ROM of platform using it.
func storeISO(t *testing.T, repositories *persistence.Repositories, files *storage.Filesystem, image []byte, platform string) romdomain.ROMFile {
	t.Helper()
	file := storeFile(t, repositories, files, image)
	if err := repositories.SaveROM(context.Background(), romdomain.ROM{
		ID: "rom-" + platform, ROMFileID: file.ID, UploaderID: "system",
		Identity: romdomain.ROMIdentity{Title: "Game", Platform: platform, IdentifiedBy: "test"},
	}); err != nil {
		t.Fatal(err)
	}
	return file
}

// compressISO compresses an ISO image of platform through the background queue and returns
// the file it became, after checking the ISO's hashes stay on record as its one track of mode
// and that the ISO downloads back exactly.
func compressISO(t *testing.T, platform string, image []byte, wantFormat romdomain.FileFormat, wantMode string) (*discs.Service, *persistence.Repositories, *storage.Filesystem, []byte, romdomain.ROMFile) {
	t.Helper()
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	file := storeISO(t, repositories, files, image, platform)
	if !service.CanCompressFile(ctx, file) {
		t.Fatal("an ISO image is not offered for compression")
	}
	if err := service.RequestCompression(ctx, file); err != nil {
		t.Fatal(err)
	}
	if compressed, err := service.CompressPending(ctx); err != nil || compressed != 1 {
		t.Fatalf("CompressPending() = %d, %v", compressed, err)
	}
	stored, err := repositories.FindROMFileByID(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Format != wantFormat || stored.CompressRequested || stored.DiscIdentity == nil {
		t.Fatalf("after compressing: format %s (want %s), requested %v, identity %v", stored.Format, wantFormat, stored.CompressRequested, stored.DiscIdentity)
	}
	if service.CanCompressFile(ctx, *stored) {
		t.Error("the CHD is offered for compression again")
	}
	tracks, err := repositories.FindDiscTracks(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Mode != wantMode || tracks[0].Hash.SHA1 != file.Hash.SHA1 || tracks[0].Size != int64(len(image)) {
		t.Fatalf("tracks = %+v, want the ISO's as %s", tracks, wantMode)
	}
	var iso bytes.Buffer
	if err := service.ISO(ctx, *stored, &iso); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(iso.Bytes(), image) {
		t.Error("the ISO downloaded from the CHD differs from the one uploaded")
	}
	return service, repositories, files, image, *stored
}

// chdKind reads which kind of disc a stored CHD holds.
func chdKind(t *testing.T, files *storage.Filesystem, file romdomain.ROMFile) chdman.DiscType {
	t.Helper()
	content, err := files.Read(context.Background(), file.StoragePath)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := chdman.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	return reader.Info().Disc
}

func TestPlayStationISOsCompressToCDCHDs(t *testing.T) {
	_, _, files, _, stored := compressISO(t, "psx", isoImage(64), romdomain.FormatCHD, "MODE1/2048")
	if kind := chdKind(t, files, stored); kind != chdman.DiscCD {
		t.Errorf("a PlayStation ISO became a %v CHD, want CD", kind)
	}
}

func TestPlayStation2ISOsTheSizeOfACDCompressToCDCHDs(t *testing.T) {
	_, _, files, _, stored := compressISO(t, "ps2", isoImage(64), romdomain.FormatCHD, "MODE1/2048")
	if kind := chdKind(t, files, stored); kind != chdman.DiscCD {
		t.Errorf("a PlayStation 2 ISO the size of a CD became a %v CHD, want CD", kind)
	}
}

func TestPlayStation2DVDsSmallerThanACDCompressToDVDCHDs(t *testing.T) {
	_, _, files, _, stored := compressISO(t, "ps2", udfImage(64), romdomain.FormatDVD, romdomain.ModeISO)
	if kind := chdKind(t, files, stored); kind != chdman.DiscDVD {
		t.Errorf("a PlayStation 2 DVD with UDF became a %v CHD, want DVD", kind)
	}
}

func TestPSPISOsCompressToDVDCHDs(t *testing.T) {
	ctx := context.Background()
	service, repositories, files, image, stored := compressISO(t, "psp", isoImage(64), romdomain.FormatDVD, romdomain.ModeISO)
	if kind := chdKind(t, files, stored); kind != chdman.DiscDVD {
		t.Errorf("a PSP ISO became a %v CHD, want DVD", kind)
	}
	// Uploading the CHD itself is a duplicate, recognized as the DVD it holds.
	chdContent, err := files.Read(ctx, stored.StoragePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Index(ctx, storeFileAt(t, repositories, files, chdContent, "rf_chd"), "Game"); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Errorf("indexing the CHD = %v, want a duplicate", err)
	}
	if err := service.Index(ctx, storeFileAt(t, repositories, files, image, "rf_again"), "Game"); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Errorf("indexing the same ISO again = %v, want a duplicate", err)
	}
}

func TestISOsCompressedToCDsAreRecognizedAgain(t *testing.T) {
	ctx := context.Background()
	service, repositories, files, image, _ := compressISO(t, "psx", isoImage(64), romdomain.FormatCHD, "MODE1/2048")
	if err := service.Index(ctx, storeFileAt(t, repositories, files, image, "rf_again"), "Game"); !fault.IsCode(err, fault.CodeROMAlreadyExists) {
		t.Errorf("indexing the same ISO again = %v, want a duplicate", err)
	}
}

// storeFileAt stores content as a file kept as uploaded with id, without recording it.
func storeFileAt(t *testing.T, _ *persistence.Repositories, files *storage.Filesystem, content []byte, id string) romdomain.ROMFile {
	t.Helper()
	ctx := context.Background()
	hash, err := romhash.New().Hash(content)
	if err != nil {
		t.Fatal(err)
	}
	key, err := files.Write(ctx, hash.SHA256, content)
	if err != nil {
		t.Fatal(err)
	}
	return romdomain.ROMFile{ID: id, Hash: hash, Size: uint64(len(content)), StoragePath: key, Format: romdomain.FormatFile}
}

func TestUploadedDVDCHDsAreIndexed(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	image := isoImage(40)
	directory := t.TempDir()
	isoPath := filepath.Join(directory, "game.iso")
	if err := os.WriteFile(isoPath, image, 0o600); err != nil {
		t.Fatal(err)
	}
	chdPath := filepath.Join(directory, "game.chd")
	if err := discimage.NewCompressor().CompressDVD(ctx, isoPath, chdPath, nil); err != nil {
		t.Fatal(err)
	}
	chdContent, err := os.ReadFile(chdPath)
	if err != nil {
		t.Fatal(err)
	}
	file := storeFile(t, repositories, files, chdContent)
	if err := service.Index(ctx, file, "Game"); err != nil {
		t.Fatal(err)
	}
	stored, err := repositories.FindROMFileByID(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Format != romdomain.FormatDVD {
		t.Fatalf("format = %s, want dvd", stored.Format)
	}
	isoHash, _ := romhash.New().Hash(image)
	tracks, err := repositories.FindDiscTracks(ctx, file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 1 || tracks[0].Hash.SHA1 != isoHash.SHA1 {
		t.Errorf("tracks = %+v, want the ISO's hashes", tracks)
	}
}

func TestOnlyISOImagesAmongPlainFilesCanCompress(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	// Whole sectors but no volume descriptor: a cartridge ROM, say.
	cartridge := make([]byte, 64*romdomain.ISOSectorBytes)
	if service.CanCompressFile(ctx, storeFile(t, repositories, files, cartridge)) {
		t.Error("a file without a volume descriptor is offered for compression")
	}
	// A volume descriptor but not whole sectors.
	ragged := append(isoImage(40), 1, 2, 3)
	if service.CanCompressFile(ctx, storeFile(t, repositories, files, ragged)) {
		t.Error("a file of partial sectors is offered for compression")
	}
	// A compressor without DVD support offers a PSP ISO no compression, but a PlayStation one.
	cdOnly, repositories2, files2 := compressionFixture(t, compressorFunc(func(context.Context, string, string, func(uint64, uint64)) error { return nil }))
	if cdOnly.CanCompressFile(ctx, storeISO(t, repositories2, files2, isoImage(40), "psp")) {
		t.Error("a PSP ISO is offered by a compressor that cannot make DVD CHDs")
	}
	if !cdOnly.CanCompressFile(ctx, storeISO(t, repositories2, files2, isoImage(41), "psx")) {
		t.Error("a PlayStation ISO is not offered by a compressor that makes CD CHDs")
	}
}

func TestISOsOnALaterDiscFollowTheirTitlesPlatform(t *testing.T) {
	ctx := context.Background()
	service, repositories, files := compressionFixture(t, discimage.NewCompressor())
	first := storeISO(t, repositories, files, isoImage(40), "psp")
	second := storeFile(t, repositories, files, isoImage(41))
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: "rom-psp", ROMFileID: first.ID, Number: 1, Filename: "Game (Disc 1).iso"}); err != nil {
		t.Fatal(err)
	}
	if err := repositories.RecordDisc(ctx, romdomain.ROMDisc{ROMID: "rom-psp", ROMFileID: second.ID, Number: 2, Filename: "Game (Disc 2).iso"}); err != nil {
		t.Fatal(err)
	}
	// The second disc is only in the title's discs, not the ROM's own file: it is a PSP disc all
	// the same, and so a DVD.
	if media, ok := service.ISOMedia(ctx, second); !ok || media != romdomain.MediaDVD {
		t.Errorf("ISOMedia(second disc) = %s, %v, want dvd", media, ok)
	}
}

func TestCompressedISOsArchiveAsCHDs(t *testing.T) {
	ctx := context.Background()
	service, _, _, _, stored := compressISO(t, "psx", isoImage(64), romdomain.FormatCHD, "MODE1/2048")
	var out bytes.Buffer
	archived := []romdomain.ArchiveDisc{{ROMFile: stored, Name: "Game (Disc 1)", Filename: "Game (Disc 1).iso"}}
	if err := service.ArchiveDiscs(ctx, "Game", archived, &out); err != nil {
		t.Fatal(err)
	}
	reader := openZip(t, out.Bytes())
	var names []string
	for _, file := range reader.File {
		names = append(names, file.Name)
	}
	if strings.Join(names, "|") != "Game (Disc 1).chd|Game.m3u" {
		t.Errorf("entries = %v, want the CHD named .chd", names)
	}
}

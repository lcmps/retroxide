package dat

import (
	"archive/zip"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	datdomain "github.com/lcmps/retroxide/domain/dat"
)

type parsedGame struct {
	game    datdomain.Game
	entries []datdomain.Entry
}

func parseString(t *testing.T, text string) (datdomain.Header, []parsedGame, error) {
	t.Helper()
	var games []parsedGame
	header, err := Parse(strings.NewReader(text), func(game datdomain.Game, entries []datdomain.Entry) error {
		games = append(games, parsedGame{game, entries})
		return nil
	})
	return header, games, err
}

func parseFile(t *testing.T, name string) (datdomain.Header, []parsedGame) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	header, games, err := parseString(t, string(content))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return header, games
}

// libretro's NES DAT lists each game twice, headered and headerless; they become one game.
func TestParseMergesRepeatedGames(t *testing.T) {
	header, games := parseFile(t, "nes.dat")
	if header.Name != "Nintendo - Nintendo Entertainment System" || header.Version != "2026.01.01" || header.Homepage != "http://example.com/dats" {
		t.Fatalf("header = %+v", header)
	}
	if len(games) != 2 {
		t.Fatalf("games = %+v", games)
	}
	alpha := games[0]
	if alpha.game.Name != "Alpha Quest (USA)" || len(alpha.entries) != 2 || alpha.entries[1].Name != "Alpha Quest (USA).unh" ||
		alpha.entries[0].SHA1 != strings.Repeat("1", 40) || alpha.entries[0].CRC32 != "0a0b0c0d" || alpha.entries[0].MD5 != "0123456789abcdef0123456789abcdef" ||
		alpha.entries[0].Size != 40976 || !reflect.DeepEqual(alpha.game.Regions, []string{"USA"}) {
		t.Fatalf("alpha = %+v", alpha)
	}
	// A multi-line rom block, escaped quotes, and flags that only the file name carries.
	beta := games[1]
	if beta.game.Name != `Beta "Blast" (Japan) (Proto 2)` || len(beta.entries) != 1 || beta.entries[0].Size != 16400 ||
		!reflect.DeepEqual(beta.game.Flags, []datdomain.Flag{datdomain.FlagAftermarket, datdomain.FlagPrototype, datdomain.FlagUnlicensed}) ||
		!reflect.DeepEqual(beta.game.Regions, []string{"Japan"}) {
		t.Fatalf("beta = %+v", beta)
	}
}

// A Redump disc reads the same from either format.
func TestParseMultiTrackDiscInBothFormats(t *testing.T) {
	_, text := parseFile(t, "discs.dat")
	header, xml := parseFile(t, "discs.xml")
	if header.Homepage != "redump.org" || header.Version != "2026-01-01" {
		t.Fatalf("xml header = %+v", header)
	}
	// The text DAT also lists disc 2 twice, once per serial, as libretro does.
	if len(text) != 2 || len(text[1].entries) != 1 || text[1].game.Disc != 2 || text[1].game.TitleKey != "Gamma Saga (Europe)" ||
		!reflect.DeepEqual(text[1].game.Serials, []string{"SLES00001"}) {
		t.Fatalf("disc 2 = %+v", text[1:])
	}
	if !reflect.DeepEqual(text[:1], xml) {
		t.Fatalf("formats differ:\n%+v\n%+v", text[:1], xml)
	}
	disc := text[0]
	if len(disc.entries) != 3 || disc.game.TitleKey != "Gamma Saga (Europe)" || disc.game.Disc != 1 || len(disc.game.Flags) != 0 {
		t.Fatalf("disc = %+v", disc)
	}
}

func TestParseParentClone(t *testing.T) {
	_, games := parseFile(t, "parent-clone.xml")
	// The nodump file has no hash to match, so its game is listed without files.
	if len(games) != 3 || games[1].game.Parent != "Delta Racer (USA)" || !games[1].entries[0].Bad ||
		!reflect.DeepEqual(games[1].game.Flags, []datdomain.Flag{datdomain.FlagBad}) || len(games[2].entries) != 0 {
		t.Fatalf("games = %+v", games)
	}
}

func TestParseRefusesTruncated(t *testing.T) {
	nes, _ := os.ReadFile(filepath.Join("testdata", "nes.dat"))
	xml, _ := os.ReadFile(filepath.Join("testdata", "discs.xml"))
	deep := "<a>" + strings.Repeat("<b>", 20) + strings.Repeat("</b>", 20) + "</a>"
	for name, text := range map[string]string{
		"clrmamepro cut in a block":  string(nes[:len(nes)-40]),
		"clrmamepro cut in a string": string(nes[:strings.Index(string(nes), "Beta")+3]),
		"xml cut":                    string(xml[:len(xml)-30]),
		"empty":                      "",
		"header only":                "clrmamepro (\n\tname \"x\"\n)\n",
		"html error page":            "<!DOCTYPE html><html><head><title>404</title></head><body>Not found</body></html>",
		"html, not well formed":      "<html><body><p>Oops<br></body></html>",
		"deep xml":                   deep,
		"deep clrmamepro":            "game (" + strings.Repeat(" a (", 20) + strings.Repeat(")", 21),
		"plain text":                 "hello world",
		"bad hash":                   "game ( name \"x\" rom ( name \"x.bin\" size 1 crc ZZZZZZZZ ) )",
		"long name":                  "game ( name \"" + strings.Repeat("x", 300) + "\" rom ( name \"x\" size 1 crc 00000000 ) )",
	} {
		if _, _, err := parseString(t, text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, _, err := parseString(t, "<datafile></datafile>"); !errors.Is(err, ErrNoGames) {
		t.Errorf("no games = %v", err)
	}
}

func TestParseLimitsEntries(t *testing.T) {
	saved := MaxEntries
	MaxEntries = 2
	defer func() { MaxEntries = saved }()
	if _, _, err := parseString(t, `game ( name "a" rom ( name "1" crc 00000000 ) rom ( name "2" crc 00000001 ) rom ( name "3" crc 00000002 ) )`); err == nil ||
		!strings.Contains(err.Error(), "more than 2") {
		t.Fatalf("err = %v", err)
	}
}

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dat.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for name, content := range files {
		writer, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpen(t *testing.T) {
	xml, _ := os.ReadFile(filepath.Join("testdata", "discs.xml"))
	reader, err := Open(writeZip(t, map[string]string{"readme.txt": "hi", "Sony - PlayStation.xml": string(xml)}))
	if err != nil {
		t.Fatal(err)
	}
	header, err := Parse(reader, func(datdomain.Game, []datdomain.Entry) error { return nil })
	reader.Close()
	if err != nil || header.Name != "Sony - PlayStation" {
		t.Fatalf("zipped DAT = %+v, %v", header, err)
	}
	if _, err := Open(writeZip(t, map[string]string{"a.dat": "x", "b.xml": "y"})); err == nil {
		t.Error("a zip with two DATs was accepted")
	}
	if _, err := Open(writeZip(t, map[string]string{"a.txt": "x"})); err == nil {
		t.Error("a zip with no DAT was accepted")
	}

	// A zip bomb stops at the limit with an error, never quietly.
	saved := MaxUnpacked
	MaxUnpacked = 1 << 10
	defer func() { MaxUnpacked = saved }()
	bomb := "game ( name \"a\" rom ( name \"a\" crc 00000000 ) )\n" + strings.Repeat(" ", 1<<20)
	reader, err = Open(writeZip(t, map[string]string{"bomb.dat": bomb}))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err := Parse(reader, func(datdomain.Game, []datdomain.Entry) error { return nil }); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb = %v", err)
	}
}

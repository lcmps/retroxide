package dat

import (
	"reflect"
	"testing"
)

func TestParseFlags(t *testing.T) {
	for _, check := range []struct {
		names []string
		want  []Flag
	}{
		{[]string{"!Clik! (World) (Proto 1)", "!Clik! (World) (Proto 1) (Aftermarket) (Unl).nes"}, []Flag{FlagAftermarket, FlagPrototype, FlagUnlicensed}},
		{[]string{"Super Mario Bros. (World)"}, nil},
		{[]string{"Game (USA) (Beta, Proto)"}, []Flag{FlagBeta, FlagPrototype}},
		{[]string{"Game (USA) (Kiosk)", "Game (Japan) (Sample)"}, []Flag{FlagDemo, FlagSample}},
		{[]string{"Game (USA) [b1]", "Game (USA) (Hack)"}, []Flag{FlagBad, FlagHack}},
		// Words that only start like a tag are not one.
		{[]string{"Demon Sword (USA)", "Game (Prototyped Edition Box)", "Game [beta]"}, nil},
		{[]string{"GAME (USA) (UNL) (PIRATE)"}, []Flag{FlagPirate, FlagUnlicensed}},
	} {
		if got := ParseFlags(check.names...); !reflect.DeepEqual(got, check.want) {
			t.Errorf("ParseFlags(%q) = %v, want %v", check.names, got, check.want)
		}
	}
}

func TestDiscsAndRegions(t *testing.T) {
	if key, disc := TitleKey("Final Fantasy VII (USA) (Disc 2)"), DiscNumber("Final Fantasy VII (USA) (Disc 2)"); key != "Final Fantasy VII (USA)" || disc != 2 {
		t.Errorf("disc 2 = %q, %d", key, disc)
	}
	if disc := DiscNumber("Game (Japan) (Disc B)"); disc != 2 {
		t.Errorf("disc B = %d", disc)
	}
	if key, disc := TitleKey("Tetris (World)"), DiscNumber("Tetris (World)"); key != "Tetris (World)" || disc != 0 {
		t.Errorf("single disc = %q, %d", key, disc)
	}
	if regions := Regions("", "Game (USA, Europe) (Rev 1)"); !reflect.DeepEqual(regions, []string{"USA", "Europe"}) {
		t.Errorf("regions from name = %v", regions)
	}
	if regions := Regions("Japan", "Game (USA)"); !reflect.DeepEqual(regions, []string{"Japan"}) {
		t.Errorf("regions from field = %v", regions)
	}
	game := NewGame("Game (USA) (Disc 1)", "", "", []Entry{{Name: "Game (USA) (Disc 1).cue"}, {Name: "Game (USA) (Disc 1) (Track 1).bin", Bad: true}})
	if game.TitleKey != "Game (USA)" || game.Disc != 1 || !reflect.DeepEqual(game.Flags, []Flag{FlagBad}) {
		t.Errorf("game = %+v", game)
	}
	if stored := JoinFlags([]Flag{FlagUnlicensed, FlagBad}); stored != "bad,unlicensed" || !reflect.DeepEqual(SplitFlags(stored), []Flag{FlagBad, FlagUnlicensed}) {
		t.Errorf("stored flags = %q", stored)
	}
}

func TestPlainTitle(t *testing.T) {
	for name, want := range map[string]string{
		"Final Fantasy VII (USA) (Disc 1)":       "Final Fantasy VII",
		"Pocket Quest (USA, Europe) (Rev 1) [b]": "Pocket Quest",
		"Super Game  (Japan)  [T-En by Group]":   "Super Game",
		"(Unl)":                                  "(Unl)",
		"Plain":                                  "Plain",
	} {
		if got := PlainTitle(name); got != want {
			t.Errorf("PlainTitle(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestRevision(t *testing.T) {
	for name, want := range map[string]string{
		"Pocket Quest (USA, Europe) (Rev 1)": "Rev 1",
		"Racer (Europe) (v1.10)":             "v1.10",
		"Racer (Europe) (En,Fr) (Rev A)":     "Rev A",
		"Plain (USA)":                        "",
		"Virtua (Japan) (Demo)":              "",
	} {
		if got := Revision(name); got != want {
			t.Errorf("Revision(%q) = %q, want %q", name, got, want)
		}
	}
}

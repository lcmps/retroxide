package dat

import "testing"

func TestGuessPlatform(t *testing.T) {
	for name, want := range map[string]string{
		"Microsoft - Xbox 360 - Datfile (3517) (2026-12-01 10-00-00)": "xbox360",
		"Microsoft - Xbox 360":                                        "xbox360",
		"Microsoft - Xbox 360 (Digital) (20261201-000000)":            "xbox360",
		"Microsoft - XBOX 360 (Games on Demand) (20261201-000000)":    "xbox360",
		"Microsoft - Xbox - Datfile (2786) (2026-12-01 10-00-00)":     "xbox",
		"Nintendo - Game Boy Color (20261201-000000)":                 "gbc",
		"nintendo - game boy (20261201-000000)":                       "gb",
		"Sony - PlayStation 3 - Datfile (7000)":                       "",
		"Sony - PlayStation - Datfile (12345)":                        "psx",
		"Panasonic - 3DO Interactive Multiplayer - Datfile (900)":     "3do",
		"Microsoft - Xbox One":                                        "",
		"Something else":                                              "",
	} {
		if got := GuessPlatform(name); got != want {
			t.Errorf("GuessPlatform(%q) = %q, want %q", name, got, want)
		}
	}
}

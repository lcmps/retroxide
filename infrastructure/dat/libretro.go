package dat

import (
	"context"
	"errors"
	"strings"

	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/infrastructure/scraper"
)

// LibretroDATs maps platform keys to their DAT in libretro-database's metadat folder. Platforms
// missing here (Wii U, Switch, PS3, Vita) get a DAT only by upload.
var LibretroDATs = map[string]string{
	"nes":       "no-intro/Nintendo - Nintendo Entertainment System",
	"fds":       "no-intro/Nintendo - Family Computer Disk System",
	"snes":      "no-intro/Nintendo - Super Nintendo Entertainment System",
	"gb":        "no-intro/Nintendo - Game Boy",
	"gbc":       "no-intro/Nintendo - Game Boy Color",
	"gba":       "no-intro/Nintendo - Game Boy Advance",
	"n64":       "no-intro/Nintendo - Nintendo 64",
	"nds":       "no-intro/Nintendo - Nintendo DS",
	"3ds":       "no-intro/Nintendo - Nintendo 3DS",
	"vb":        "no-intro/Nintendo - Virtual Boy",
	"pokemini":  "no-intro/Nintendo - Pokemon Mini",
	"sg1000":    "no-intro/Sega - SG-1000",
	"sms":       "no-intro/Sega - Master System - Mark III",
	"gg":        "no-intro/Sega - Game Gear",
	"genesis":   "no-intro/Sega - Mega Drive - Genesis",
	"32x":       "no-intro/Sega - 32X",
	"pce":       "no-intro/NEC - PC Engine - TurboGrafx 16",
	"ngp":       "no-intro/SNK - Neo Geo Pocket",
	"ngpc":      "no-intro/SNK - Neo Geo Pocket Color",
	"ws":        "no-intro/Bandai - WonderSwan",
	"wsc":       "no-intro/Bandai - WonderSwan Color",
	"a2600":     "no-intro/Atari - 2600",
	"a7800":     "no-intro/Atari - 7800",
	"lynx":      "no-intro/Atari - Lynx",
	"jaguar":    "no-intro/Atari - Jaguar",
	"coleco":    "no-intro/Coleco - ColecoVision",
	"vectrex":   "no-intro/GCE - Vectrex",
	"intv":      "no-intro/Mattel - Intellivision",
	"psx":       "redump/Sony - PlayStation",
	"ps2":       "redump/Sony - PlayStation 2",
	"psp":       "redump/Sony - PlayStation Portable",
	"saturn":    "redump/Sega - Saturn",
	"segacd":    "redump/Sega - Mega-CD - Sega CD",
	"dreamcast": "redump/Sega - Dreamcast",
	"pcecd":     "redump/NEC - PC Engine CD - TurboGrafx-CD",
	"gc":        "redump/Nintendo - GameCube",
	"wii":       "redump/Nintendo - Wii",
	"3do":       "redump/The 3DO Company - 3DO",
	"xbox":      "redump/Microsoft - Xbox",
	"xbox360":   "redump/Microsoft - Xbox 360",
}

// LibretroKind is the kind of platform's libretro DAT.
func LibretroKind(platform string) datdomain.Kind {
	if strings.HasPrefix(LibretroDATs[platform], "redump/") {
		return datdomain.KindRedump
	}
	return datdomain.KindNoIntro
}

// redumpSystems are Redump's own system names where they differ from libretro's.
var redumpSystems = map[string]string{
	"Sega - Mega CD & Sega CD":                "segacd",
	"NEC - PC Engine CD & TurboGrafx CD":      "pcecd",
	"Panasonic - 3DO Interactive Multiplayer": "3do",
	"Nintendo - Wii - Disc":                   "wii",
}

// GuessPlatform names the platform a DAT is for from its header name, as No-Intro and Redump
// write them ("Nintendo - Game Boy Color (20240101-000000)", "Sony - PlayStation - Datfile
// (12345)"), or returns "" when it cannot tell. Case is ignored: No-Intro writes both "Xbox 360"
// and "XBOX 360".
func GuessPlatform(name string) string {
	name = strings.TrimSpace(name)
	best, bestLength := "", 0
	consider := func(system, platform string) {
		if len(system) <= bestLength || len(name) < len(system) || !strings.EqualFold(name[:len(system)], system) {
			return
		}
		// The system name ends there: "Sony - PlayStation 3" is not "Sony - PlayStation".
		if rest := name[len(system):]; rest != "" && !strings.HasPrefix(rest, " (") && !strings.HasPrefix(rest, " - ") {
			return
		}
		best, bestLength = platform, len(system)
	}
	for platform, database := range LibretroDATs {
		consider(database[strings.IndexByte(database, '/')+1:], platform)
	}
	for system, platform := range redumpSystems {
		consider(system, platform)
	}
	return best
}

// Downloader fetches libretro databases into a disk cache.
type Downloader interface {
	Database(ctx context.Context, name string, revalidate bool) (string, error)
}

// Libretro fetches platforms' DATs from libretro-database.
type Libretro struct {
	downloader Downloader
}

func NewLibretro(downloader Downloader) *Libretro {
	return &Libretro{downloader: downloader}
}

// Has reports whether libretro keeps a DAT for platform.
func (libretro *Libretro) Has(platform string) bool {
	_, ok := LibretroDATs[platform]
	return ok
}

// Kind is the kind of platform's libretro DAT.
func (libretro *Libretro) Kind(platform string) datdomain.Kind { return LibretroKind(platform) }

// Fetch returns the path of platform's DAT, downloaded or cached; "" when libretro has none.
func (libretro *Libretro) Fetch(ctx context.Context, platform string, revalidate bool) (string, error) {
	name, ok := LibretroDATs[platform]
	if !ok {
		return "", nil
	}
	path, err := libretro.downloader.Database(ctx, name, revalidate)
	if errors.Is(err, scraper.ErrNoDatabase) {
		return "", nil
	}
	return path, err
}

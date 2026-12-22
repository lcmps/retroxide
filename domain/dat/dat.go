// Package dat describes ROM DATs, the lists of known good dumps that No-Intro (cartridges) and
// Redump (discs) publish, and what checking a file against them found.
package dat

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Header is what a DAT says about itself.
type Header struct {
	Name, Description, Version, Homepage string
}

// Entry is one file of a game, with its hashes in lower case.
type Entry struct {
	Name  string
	Size  int64
	CRC32 string
	MD5   string
	SHA1  string
	// Bad marks a file the DAT lists as a known bad dump.
	Bad bool
}

// Game is one title of a DAT, such as one disc of a multi-disc game.
type Game struct {
	Name string
	// TitleKey is the name without its disc number, which every disc of a game shares.
	TitleKey string
	// Parent is the game this one is a clone of, in a parent/clone DAT.
	Parent  string
	Regions []string
	Flags   []Flag
	// Disc is the disc number, for one disc of a multi-disc game.
	Disc int
	// Serials are the game's product codes, reduced by rom.SerialKey, each once.
	Serials []string
}

// Kind is who maintains a DAT.
type Kind string

const (
	KindNoIntro Kind = "no-intro"
	KindRedump  Kind = "redump"
	KindOther   Kind = "other"
)

// Source is where a DAT came from.
type Source string

const (
	SourceLibretro Source = "libretro"
	SourceUpload   Source = "upload"
)

// State is how far a DAT's import has got.
type State string

const (
	StatePending   State = "pending"
	StateImporting State = "importing"
	StateActive    State = "active"
	StateFailed    State = "failed"
	StateRetired   State = "retired"
)

// Tracks says how a disc is checked: by its first track only (all libretro's Redump DATs list),
// or by every track.
type Tracks string

const (
	TracksFirst Tracks = "first"
	TracksAll   Tracks = "all"
)

// Status is how checking a file against its platform's DAT went.
type Status string

const (
	// StatusVerified: the file is a dump the DAT knows.
	StatusVerified Status = "verified"
	// StatusMismatch: part of the file matches a game, the rest does not, such as a disc with
	// one track changed.
	StatusMismatch Status = "mismatch"
	// StatusUnknown: the DAT does not know the file.
	StatusUnknown Status = "unknown"
	// StatusNoDAT: there is no DAT for the file's platform.
	StatusNoDAT Status = "no_dat"
	// StatusUnsupported: the file is stored in a form whose hash is not the dump's, such as a
	// CSO or a zip.
	StatusUnsupported Status = "unsupported"
	// StatusPending: the file was not checked yet. It is never stored; the API gives it for
	// files without a check.
	StatusPending Status = "pending"
)

// Statuses lists every status, in the order they are shown.
func Statuses() []Status {
	return []Status{StatusVerified, StatusMismatch, StatusUnknown, StatusNoDAT, StatusUnsupported}
}

// Flag marks something a DAT's names say about a game besides how good the dump is.
type Flag string

const (
	FlagBad         Flag = "bad"
	FlagUnlicensed  Flag = "unlicensed"
	FlagAftermarket Flag = "aftermarket"
	FlagPirate      Flag = "pirate"
	FlagPrototype   Flag = "prototype"
	FlagBeta        Flag = "beta"
	FlagDemo        Flag = "demo"
	FlagSample      Flag = "sample"
	FlagHack        Flag = "hack"
)

// Flags lists every flag.
func Flags() []Flag {
	return []Flag{FlagBad, FlagUnlicensed, FlagAftermarket, FlagPirate, FlagPrototype, FlagBeta, FlagDemo, FlagSample, FlagHack}
}

// ParseFlag reads a flag's name; ok is false for an unknown one.
func ParseFlag(name string) (Flag, bool) {
	flag := Flag(strings.TrimSpace(strings.ToLower(name)))
	return flag, slices.Contains(Flags(), flag)
}

// flagWords maps the start of a tag in round brackets to its flag. A tag is one of a group's
// comma-separated parts, such as "Proto 1" in "(Proto 1)" or "Beta" in "(Beta, Proto)".
var flagWords = []struct {
	word string
	flag Flag
}{
	{"unl", FlagUnlicensed},
	{"unlicensed", FlagUnlicensed},
	{"aftermarket", FlagAftermarket},
	{"pirate", FlagPirate},
	{"proto", FlagPrototype},
	{"prototype", FlagPrototype},
	{"beta", FlagBeta},
	{"demo", FlagDemo},
	{"kiosk", FlagDemo},
	{"sample", FlagSample},
	{"hack", FlagHack},
}

var (
	roundGroup  = regexp.MustCompile(`\(([^()]*)\)`)
	squareGroup = regexp.MustCompile(`\[([^\[\]]*)\]`)
	discTag     = regexp.MustCompile(`(?i)\s*\(Disc ([0-9]+|[A-Z])(?: of [0-9]+)?\)`)
	anyTag      = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]`)
	revisionTag = regexp.MustCompile(`(?i)^(rev [0-9a-z.]+|v[0-9][0-9a-z.]*)$`)
)

// ParseFlags reads the flags of the names given, such as a game's name and its files' names,
// and returns them sorted, each once.
func ParseFlags(names ...string) []Flag {
	var flags []Flag
	add := func(flag Flag) {
		if !slices.Contains(flags, flag) {
			flags = append(flags, flag)
		}
	}
	for _, name := range names {
		for _, group := range roundGroup.FindAllStringSubmatch(name, -1) {
			for tag := range strings.SplitSeq(group[1], ",") {
				tag = strings.ToLower(strings.TrimSpace(tag))
				for _, known := range flagWords {
					if tag == known.word || strings.HasPrefix(tag, known.word+" ") {
						add(known.flag)
					}
				}
			}
		}
		for _, group := range squareGroup.FindAllStringSubmatch(name, -1) {
			tag := strings.ToLower(strings.TrimSpace(group[1]))
			// [b], [b1], [b2]...: a bad dump, in the older TOSEC/GoodTools style.
			if tag == "b" || (strings.HasPrefix(tag, "b") && len(tag) > 1 && isDigits(tag[1:])) {
				add(FlagBad)
			}
		}
	}
	slices.Sort(flags)
	return flags
}

func isDigits(text string) bool {
	for _, char := range text {
		if char < '0' || char > '9' {
			return false
		}
	}
	return text != ""
}

// TitleKey is a game's name without its disc number, so every disc of a game shares it.
func TitleKey(name string) string {
	return strings.TrimSpace(discTag.ReplaceAllString(name, ""))
}

// PlainTitle is a game's name without its tags in round or square brackets: "Final Fantasy VII
// (USA) (Disc 1)" is "Final Fantasy VII". A name that is only tags is kept whole.
func PlainTitle(name string) string {
	plain := strings.Join(strings.Fields(anyTag.ReplaceAllString(name, " ")), " ")
	if plain == "" {
		return strings.TrimSpace(name)
	}
	return plain
}

// Revision reads a game's revision from its name, as No-Intro and Redump tag it: "Rev 1" in
// "Game (USA) (Rev 1)", "v1.1" in "Game (Europe) (v1.1)"; "" when it has none.
func Revision(name string) string {
	for _, group := range roundGroup.FindAllStringSubmatch(name, -1) {
		if tag := strings.TrimSpace(group[1]); revisionTag.MatchString(tag) {
			return tag
		}
	}
	return ""
}

// DiscNumber reads the disc number from a name such as "Game (USA) (Disc 2)"; it is 0 for a
// name without one. Lettered discs count from A as 1.
func DiscNumber(name string) int {
	match := discTag.FindStringSubmatch(name)
	if match == nil {
		return 0
	}
	if number, err := strconv.Atoi(match[1]); err == nil {
		return number
	}
	return int(strings.ToUpper(match[1])[0]-'A') + 1
}

// Regions reads a game's regions: from the DAT's region field when it has one, otherwise from
// the first group in round brackets of its name, as No-Intro and Redump name games.
func Regions(field, name string) []string {
	text := strings.TrimSpace(field)
	if text == "" {
		if group := roundGroup.FindStringSubmatch(name); group != nil {
			text = group[1]
		}
	}
	var regions []string
	for region := range strings.SplitSeq(text, ",") {
		if region = strings.TrimSpace(region); region != "" && !slices.Contains(regions, region) {
			regions = append(regions, region)
		}
	}
	return regions
}

// NewGame fills in what a game's name says: its title key, disc number and, with its files'
// names, its flags. regionField is the DAT's region field, if any.
func NewGame(name, parent, regionField string, entries []Entry) Game {
	names := make([]string, 0, len(entries)+1)
	names = append(names, name)
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	flags := ParseFlags(names...)
	for _, entry := range entries {
		if entry.Bad && !slices.Contains(flags, FlagBad) {
			flags = append(flags, FlagBad)
			slices.Sort(flags)
		}
	}
	return Game{
		Name: name, TitleKey: TitleKey(name), Parent: parent, Regions: Regions(regionField, name),
		Flags: flags, Disc: DiscNumber(name),
	}
}

// JoinFlags writes flags as stored: comma separated, sorted.
func JoinFlags(flags []Flag) string {
	parts := make([]string, len(flags))
	for index, flag := range flags {
		parts[index] = string(flag)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// SplitFlags reads flags as stored.
func SplitFlags(stored string) []Flag {
	if stored == "" {
		return nil
	}
	var flags []Flag
	for part := range strings.SplitSeq(stored, ",") {
		if flag, ok := ParseFlag(part); ok {
			flags = append(flags, flag)
		}
	}
	return flags
}

// IsSheet reports whether a file of a disc game is its cue or gdi sheet, whose text varies
// between tools and so is never matched.
func IsSheet(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".cue") || strings.HasSuffix(lower, ".gdi")
}

// KindOf tells a DAT's source from its header.
func KindOf(header Header) Kind {
	text := strings.ToLower(header.Name + " " + header.Description + " " + header.Homepage)
	switch {
	case strings.Contains(text, "redump") || strings.Contains(text, "datfile"):
		return KindRedump
	case strings.Contains(text, "no-intro") || strings.Contains(text, "dat-o-matic"):
		return KindNoIntro
	}
	return KindOther
}

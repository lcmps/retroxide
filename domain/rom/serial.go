package rom

import (
	"regexp"
	"strings"
)

// DiscSerial is the product code a disc carries in its own files, such as SLUS-20312, and the
// platform whose discs carry it that way. The zero value is a disc without one.
type DiscSerial struct {
	Platform string
	Serial   string
	// XISO tells an Xbox disc image rebuilt from its game partition alone, which no DAT lists.
	XISO bool
}

var (
	// playStationSerial is four letters and five digits, however they are separated: the boot
	// file SLUS_203.12, a UMD's ULUS-10351, and the DATs' SLUS-20312, SLES---54150 and
	// SLPM-65002-0 (a numbered copy of one serial).
	playStationSerial = regexp.MustCompile(`^([A-Z]{4})[-_ ]*([0-9]{3})\.?([0-9]{2})`)
	// bootLine is the line of SYSTEM.CNF naming the program to start: BOOT on a PlayStation
	// disc, BOOT2 on a PlayStation 2 one.
	bootLine = regexp.MustCompile(`(?im)^[ \t]*(BOOT2?)[ \t]*=[ \t]*cdrom[0-9]*:([^;\r\n]*)`)
)

// maxSerialLength is the most characters of a serial that are kept.
const maxSerialLength = 32

// SerialKey reduces a serial to what a disc and a DAT write alike: SLUS20312 for SLUS_203.12 and
// SLUS-20312, T6804G for T-6804G, 81071 for MK-81071.
func SerialKey(serial string) string {
	upper := strings.ToUpper(strings.TrimSpace(serial))
	if match := playStationSerial.FindStringSubmatch(upper); match != nil {
		return match[1] + match[2] + match[3]
	}
	key := strings.Map(func(char rune) rune {
		if char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			return char
		}
		return -1
	}, upper)
	// Sega's own discs start with MK-, which the DATs leave out of some.
	if len(key) > 2 && strings.HasPrefix(key, "MK") && key[2] >= '0' && key[2] <= '9' {
		key = key[2:]
	}
	return key[:min(len(key), maxSerialLength)]
}

// playStationCode writes a PlayStation serial as printed on the disc, SLUS-20312, or "".
func playStationCode(text string) string {
	match := playStationSerial.FindStringSubmatch(strings.ToUpper(text))
	if match == nil {
		return ""
	}
	return match[1] + "-" + match[2] + match[3]
}

// SerialFromSystemCNF reads a PlayStation or PlayStation 2 disc's serial from its SYSTEM.CNF,
// whose boot program is named after it. ok is false when it is not, as on some early and
// unlicensed discs.
func SerialFromSystemCNF(content []byte) (DiscSerial, bool) {
	found, ok := DiscSerial{}, false
	for _, match := range bootLine.FindAllSubmatch(content, -1) {
		program := string(match[2])
		code := playStationCode(strings.TrimSpace(program[strings.LastIndexAny(program, `\/`)+1:]))
		if code == "" {
			continue
		}
		if strings.EqualFold(string(match[1]), "BOOT2") {
			return DiscSerial{Platform: "ps2", Serial: code}, true
		}
		found, ok = DiscSerial{Platform: "psx", Serial: code}, true
	}
	return found, ok
}

// SerialFromUMDData reads a PSP disc's serial from its UMD_DATA.BIN: "ULUS-10351|...".
func SerialFromUMDData(content []byte) (DiscSerial, bool) {
	code := playStationCode(string(content))
	return DiscSerial{Platform: "psp", Serial: code}, code != ""
}

// SerialFromSegaHeader reads a Saturn or Mega-CD disc's serial from its first sector.
func SerialFromSegaHeader(sector []byte) (DiscSerial, bool) {
	const saturnField, megaCDField = 0x20, 0x180
	switch {
	case len(sector) >= saturnField+10 && strings.HasPrefix(string(sector), "SEGA SEGASATURN "):
		serial := printable(sector[saturnField : saturnField+10])
		return DiscSerial{Platform: "saturn", Serial: serial}, SerialKey(serial) != ""
	case len(sector) >= megaCDField+14 && strings.HasPrefix(string(sector), "SEGADISC"):
		// "GM T-86015 -00": the kind of disc, the serial, and its revision.
		field := strings.TrimPrefix(printable(sector[megaCDField:megaCDField+14]), "GM ")
		if cut := strings.LastIndexByte(field, '-'); cut > 0 && len(field)-cut == 3 && len(SerialKey(field[:cut])) > 2 {
			field = field[:cut]
		}
		field = strings.TrimSpace(field)
		return DiscSerial{Platform: "segacd", Serial: field}, SerialKey(field) != ""
	}
	return DiscSerial{}, false
}

// printable is text's ASCII characters, without spaces around them.
func printable(text []byte) string {
	return strings.TrimSpace(strings.Map(func(char rune) rune {
		if char < ' ' || char > '~' {
			return -1
		}
		return char
	}, string(text)))
}

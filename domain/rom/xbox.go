package rom

import (
	"encoding/binary"
	"fmt"
)

// An Xbox game names itself in the headers of the program a disc starts: default.xbe on an
// original Xbox disc, default.xex on an Xbox 360 one. Both carry the game's title ID, which is
// the serial printed on the disc in another form.
const (
	xbeMagic = "XBEH"
	xexMagic = "XEX2"
	// MaxXboxHeaderBytes bounds how much of a program's start is read for its headers, far
	// more than a game's take.
	MaxXboxHeaderBytes = 64 << 10
	// xexExecutionInfo is the key of an XEX's optional header that holds its title ID.
	xexExecutionInfo = 0x00040006
)

// XboxTitleSerial writes a title ID as the serial printed on the disc and listed in the DATs: the
// publisher's two characters, then the game's number in decimal, 0x4D530046 as MS-070 and
// 0x4D5307E6 as MS-2022. It is "" for an ID whose first two bytes are not letters or digits.
func XboxTitleSerial(titleID uint32) string {
	first, second := byte(titleID>>24), byte(titleID>>16)
	if !isSerialCharacter(first) || !isSerialCharacter(second) {
		return ""
	}
	return fmt.Sprintf("%c%c-%03d", first, second, titleID&0xFFFF)
}

func isSerialCharacter(char byte) bool {
	return char >= 'A' && char <= 'Z' || char >= '0' && char <= '9'
}

// XboxHeaderBytes tells, from the first bytes of an Xbox program, how many of them hold its
// headers, at most MaxXboxHeaderBytes; ok is false for a file that is no Xbox program.
func XboxHeaderBytes(start []byte) (size int, ok bool) {
	var declared uint32
	switch {
	case len(start) >= 0x10C && string(start[:4]) == xbeMagic:
		declared = binary.LittleEndian.Uint32(start[0x108:])
	case len(start) >= 0x0C && string(start[:4]) == xexMagic:
		// The program itself starts right after the headers.
		declared = binary.BigEndian.Uint32(start[0x08:])
	default:
		return 0, false
	}
	return int(min(declared, MaxXboxHeaderBytes)), declared > 0
}

// SerialFromXboxHeaders reads the serial of the game an Xbox program belongs to from its headers,
// as many bytes as XboxHeaderBytes tells.
func SerialFromXboxHeaders(headers []byte) (DiscSerial, bool) {
	var titleID uint32
	var platform string
	switch {
	case len(headers) >= 4 && string(headers[:4]) == xbeMagic:
		id, ok := xbeTitleID(headers)
		if !ok {
			return DiscSerial{}, false
		}
		titleID, platform = id, "xbox"
	case len(headers) >= 4 && string(headers[:4]) == xexMagic:
		id, ok := xexTitleID(headers)
		if !ok {
			return DiscSerial{}, false
		}
		titleID, platform = id, "xbox360"
	default:
		return DiscSerial{}, false
	}
	serial := XboxTitleSerial(titleID)
	return DiscSerial{Platform: platform, Serial: serial}, serial != ""
}

// xbeTitleID reads the title ID from an XBE's certificate. The headers give where they are and
// where the certificate is as addresses in memory, so the certificate lies at the difference.
func xbeTitleID(headers []byte) (uint32, bool) {
	const baseAddress, certificateAddress, titleIDOffset = 0x104, 0x118, 8
	if len(headers) < certificateAddress+4 {
		return 0, false
	}
	base := binary.LittleEndian.Uint32(headers[baseAddress:])
	certificate := binary.LittleEndian.Uint32(headers[certificateAddress:])
	if certificate < base {
		return 0, false
	}
	offset := uint64(certificate-base) + titleIDOffset
	if offset+4 > uint64(len(headers)) {
		return 0, false
	}
	return binary.LittleEndian.Uint32(headers[offset:]), true
}

// xexTitleID reads the title ID from an XEX's execution info, one of the optional headers listed
// after its fixed ones: a key and, for a header longer than four bytes, where it lies.
func xexTitleID(headers []byte) (uint32, bool) {
	const countOffset, listOffset, titleIDOffset = 0x14, 0x18, 12
	if len(headers) < listOffset {
		return 0, false
	}
	count := uint64(binary.BigEndian.Uint32(headers[countOffset:]))
	for index := range min(count, uint64(len(headers)-listOffset)/8) {
		entry := headers[listOffset+index*8:]
		if binary.BigEndian.Uint32(entry) != xexExecutionInfo {
			continue
		}
		offset := uint64(binary.BigEndian.Uint32(entry[4:])) + titleIDOffset
		if offset+4 > uint64(len(headers)) {
			return 0, false
		}
		return binary.BigEndian.Uint32(headers[offset:]), true
	}
	return 0, false
}

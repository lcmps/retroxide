package rom

import (
	"encoding/binary"
	"testing"
)

func TestXboxTitleSerial(t *testing.T) {
	for id, want := range map[uint32]string{
		0x4D530046: "MS-070",  // Phantom Dust
		0x4D5307E6: "MS-2022", // Halo 3
		0x315A07D1: "1Z-2001",
		0x45410004: "EA-004",
		0x00000001: "",
		0x6D730001: "", // lower case is no publisher code
	} {
		if got := XboxTitleSerial(id); got != want {
			t.Errorf("XboxTitleSerial(%#x) = %q, want %q", id, got, want)
		}
	}
}

// XBEHeaders is an XBE's headers with its certificate at certificate bytes in.
func XBEHeaders(titleID uint32, certificate int) []byte {
	headers := make([]byte, certificate+0x1D0)
	copy(headers, xbeMagic)
	const base = 0x10000
	binary.LittleEndian.PutUint32(headers[0x104:], base)
	binary.LittleEndian.PutUint32(headers[0x108:], uint32(len(headers)))
	binary.LittleEndian.PutUint32(headers[0x118:], base+uint32(certificate))
	binary.LittleEndian.PutUint32(headers[certificate+8:], titleID)
	return headers
}

// XEXHeaders is an XEX's headers with its execution info at info bytes in, after another
// optional header.
func XEXHeaders(titleID uint32, info int) []byte {
	headers := make([]byte, info+24)
	copy(headers, xexMagic)
	binary.BigEndian.PutUint32(headers[0x08:], uint32(len(headers)))
	binary.BigEndian.PutUint32(headers[0x14:], 2)
	binary.BigEndian.PutUint32(headers[0x18:], 0x000002FF)
	binary.BigEndian.PutUint32(headers[0x20:], xexExecutionInfo)
	binary.BigEndian.PutUint32(headers[0x24:], uint32(info))
	binary.BigEndian.PutUint32(headers[info+12:], titleID)
	return headers
}

func TestSerialFromXboxHeaders(t *testing.T) {
	for name, test := range map[string]struct {
		headers []byte
		want    DiscSerial
	}{
		"xbe":           {XBEHeaders(0x4D530046, 0x178), DiscSerial{Platform: "xbox", Serial: "MS-070"}},
		"xex":           {XEXHeaders(0x4D5307E6, 0x400), DiscSerial{Platform: "xbox360", Serial: "MS-2022"}},
		"xbe cut short": {XBEHeaders(0x4D530046, 0x178)[:0x17C], DiscSerial{}},
		"xex cut short": {XEXHeaders(0x4D5307E6, 0x400)[:0x40C], DiscSerial{}},
		"no xbox file":  {[]byte("MZ\x90\x00 not an xbox program at all"), DiscSerial{}},
		"empty":         {nil, DiscSerial{}},
	} {
		t.Run(name, func(t *testing.T) {
			got, ok := SerialFromXboxHeaders(test.headers)
			if got != test.want || ok != (test.want.Serial != "") {
				t.Fatalf("got %+v, %v; want %+v", got, ok, test.want)
			}
			if size, ok := XboxHeaderBytes(test.headers); ok && size != len(test.headers) && len(test.headers) > 0x200 && test.want.Serial != "" {
				t.Fatalf("header bytes = %d, want %d", size, len(test.headers))
			}
		})
	}
}

package factory

import (
	"context"
	"encoding/binary"
	"testing"

	appdat "github.com/lcmps/retroxide/application/dat"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// xbeProgram is an XBE whose certificate, holding titleID, is past its first sector.
func xbeProgram(titleID uint32) []byte {
	const base, certificate = 0x10000, 0x900
	program := make([]byte, 0x1000)
	copy(program, "XBEH")
	binary.LittleEndian.PutUint32(program[0x104:], base)
	binary.LittleEndian.PutUint32(program[0x108:], uint32(len(program)))
	binary.LittleEndian.PutUint32(program[0x118:], base+certificate)
	binary.LittleEndian.PutUint32(program[certificate+8:], titleID)
	return program
}

// xexProgram is an XEX whose execution info, holding titleID, follows another optional header.
func xexProgram(titleID uint32) []byte {
	const info = 0x900
	program := make([]byte, 0x1000)
	copy(program, "XEX2")
	binary.BigEndian.PutUint32(program[0x08:], uint32(len(program)))
	binary.BigEndian.PutUint32(program[0x14:], 2)
	binary.BigEndian.PutUint32(program[0x18:], 0x000002FF)
	binary.BigEndian.PutUint32(program[0x20:], 0x00040006)
	binary.BigEndian.PutUint32(program[0x24:], info)
	binary.BigEndian.PutUint32(program[info+12:], titleID)
	return program
}

// xboxImage is an Xbox disc image whose game partition starts at sector partition and whose root
// directory holds a folder and the named programs, as a binary tree. A partition past the start
// is preceded by an ISO 9660 video partition, as on a full dump.
func xboxImage(partition int, filler string, programs map[string][]byte) []byte {
	const descriptorSector, rootSector, firstFileSector, sectorsPerFile = 32, 34, 36, 2
	sectors := partition + firstFileSector + len(programs)*sectorsPerFile + 1
	image := make([]byte, sectors*romdomain.ISOSectorBytes)
	sector := func(number int) []byte { return image[(partition+number)*romdomain.ISOSectorBytes:] }
	if partition > 0 {
		copy(image[romdomain.VolumeDescriptorSector*romdomain.ISOSectorBytes:], "\x01CD001\x01")
	}
	descriptor := sector(descriptorSector)
	copy(descriptor, "MICROSOFT*XBOX*MEDIA")
	binary.LittleEndian.PutUint32(descriptor[20:], rootSector)
	binary.LittleEndian.PutUint32(descriptor[24:], romdomain.ISOSectorBytes)
	copy(descriptor[romdomain.ISOSectorBytes-20:], "MICROSOFT*XBOX*MEDIA")

	root := sector(rootSector)[:romdomain.ISOSectorBytes]
	for index := range root {
		root[index] = 0xFF
	}
	offset := 0
	entry := func(name string, lba, size uint32, attributes byte, right int) {
		binary.LittleEndian.PutUint16(root[offset:], 0)
		binary.LittleEndian.PutUint16(root[offset+2:], uint16(right/4))
		binary.LittleEndian.PutUint32(root[offset+4:], lba)
		binary.LittleEndian.PutUint32(root[offset+8:], size)
		root[offset+12], root[offset+13] = attributes, byte(len(name))
		copy(root[offset+14:], name)
		offset = (offset + 14 + len(name) + 3) / 4 * 4
	}
	names := make([]string, 0, len(programs))
	for name := range programs {
		names = append(names, name)
	}
	lengths := 0
	next := func(name string) int { lengths += (14 + len(name) + 3) / 4 * 4; return lengths }
	following := 0
	if len(names) > 0 {
		following = next("media")
	}
	entry("media", 0, 0, 0x10, following)
	for index, name := range names {
		lba := firstFileSector + index*sectorsPerFile
		copy(sector(lba), programs[name])
		right := 0
		if index+1 < len(names) {
			right = next(name)
		}
		entry(name, uint32(lba), uint32(len(programs[name])), 0x20, right)
	}
	copy(image[len(image)-len(filler):], filler)
	return image
}

func TestIdentifyXboxDiscsBySerial(t *testing.T) {
	const xgd3 = 0x02080000 / romdomain.ISOSectorBytes
	phantom := map[string][]byte{"default.xbe": xbeProgram(0x4D530046)}
	for _, test := range []struct {
		name     string
		content  []byte
		platform string
		title    string
		xiso     bool
	}{
		{"xiso", xboxImage(0, "xiso", phantom), "xbox", "Phantom Dust", true},
		{"xiso in a dvd chd", compressed(t, xboxImage(0, "chd", phantom), ""), "xbox", "Phantom Dust", true},
		{"full dump", xboxImage(xgd3, "full", phantom), "xbox", "Phantom Dust", false},
		// An Xbox 360 disc may carry an XBE as well, which only says the disc is for an Xbox 360.
		{"xbox 360", xboxImage(0, "360", map[string][]byte{"default.xbe": xbeProgram(0x4D530001), "default.xex": xexProgram(0x4D5307E6)}), "xbox360", "Halo 3", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, nil)
			serialDAT(t, repositories, "xbox", map[string]string{"Phantom Dust (USA) (En,Ja)": "MS-070", "Phantom Dust (Japan, Asia) (En,Ja)": "MS-070", "Halo (USA)": "MS-001"})
			serialDAT(t, repositories, "xbox360", map[string]string{"Halo 3 (USA)": "MS-2022"})
			verifier := appdat.NewVerifier(repositories, files, nil).WithSerials(service)
			fileID, romID := storeNamedDisc(t, service, repositories, files, test.content, "game.iso")
			got := verification(t, repositories, verifier, fileID)
			if got.Platform != test.platform || got.Status != datdomain.StatusUnknown || got.Serial == nil || got.Serial.Platform != test.platform || got.Serial.XISO != test.xiso {
				t.Fatalf("file = %+v, serial %+v", got, got.Serial)
			}
			// The ROM's page reads it with the check, to label the badge.
			checks, err := repositories.FileVerifications(context.Background(), []string{fileID})
			if err != nil || checks[fileID].XISO != test.xiso {
				t.Fatalf("verification = %+v, %v", checks[fileID], err)
			}
			if identity := findROM(t, repositories, romID); identity.Title != test.title || identity.IdentifiedBy != romdomain.IdentifiedByDAT {
				t.Fatalf("rom = %+v", identity)
			}
		})
	}
}

func TestDamagedXboxDiscs(t *testing.T) {
	phantom := map[string][]byte{"default.xbe": xbeProgram(0x4D530046)}
	// The program's entry, after the folder's 20 bytes, names itself as the entry before it.
	looped := xboxImage(0, "loop", phantom)
	binary.LittleEndian.PutUint16(looped[34*2048+20:], 20/4)
	for name, test := range map[string]struct {
		image []byte
		want  string
	}{
		"no program":      {xboxImage(0, "none", map[string][]byte{"readme.txt": []byte("hello")}), ""},
		"program cut":     {xboxImage(0, "cut", map[string][]byte{"default.xbe": xbeProgram(0x4D530046)[:0x200]}), ""},
		"descriptor torn": {func() []byte { image := xboxImage(0, "torn", phantom); image[32*2048+2040] = 'x'; return image }(), ""},
		"image cut":       {xboxImage(0, "short", phantom)[:33*2048], ""},
		// A directory whose entries lead in a circle is read once.
		"directory looped": {looped, "MS-070"},
	} {
		t.Run(name, func(t *testing.T) {
			service, repositories, files := compressionFixture(t, nil)
			fileID, _ := storeNamedDisc(t, service, repositories, files, test.image, "game.iso")
			serial, err := service.DiscSerial(context.Background(), fileID)
			if err != nil || serial.Serial != test.want {
				t.Fatalf("serial = %+v, %v; want %q", serial, err, test.want)
			}
		})
	}
}

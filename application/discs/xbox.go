package discs

import (
	"encoding/binary"
	"strings"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// xboxMedia marks the volume descriptor of an Xbox disc's file system (XDVDFS), at the start
// and the end of the partition's sector 32.
const (
	xboxMedia            = "MICROSOFT*XBOX*MEDIA"
	xboxDescriptorSector = 32
)

// xboxPartitions are the sectors an Xbox disc image's game partition may start at. An XISO,
// rebuilt from the game's files, holds only that partition; a full dump has it after the video
// partition, at a place set by the kind of disc: XGD1 for the original Xbox, XGD2 and XGD3 for
// the Xbox 360.
var xboxPartitions = []uint32{
	0,
	0x18300000 / romdomain.ISOSectorBytes, // XGD1
	0x0FD90000 / romdomain.ISOSectorBytes, // XGD2
	0x02080000 / romdomain.ISOSectorBytes, // XGD3
}

// xboxPrograms are the programs an Xbox disc starts, by preference: an Xbox 360 disc may hold an
// XBE too, which only tells an original Xbox that the disc is not for it.
var xboxPrograms = []string{"DEFAULT.XEX", "DEFAULT.XBE"}

// readXboxSerial finds an Xbox disc's serial from the title ID in the program it starts. A disc
// that is no Xbox disc, or whose program cannot be found, gives the zero value.
func readXboxSerial(sectors SectorReader) (romdomain.DiscSerial, error) {
	sector := make([]byte, romdomain.ISOSectorBytes)
	for _, partition := range xboxPartitions {
		if err := sectors.ReadUserData(partition+xboxDescriptorSector, sector); err != nil {
			if ignoreEnd(err) == nil {
				continue
			}
			return romdomain.DiscSerial{}, err
		}
		if string(sector[:len(xboxMedia)]) != xboxMedia || string(sector[len(sector)-len(xboxMedia):]) != xboxMedia {
			continue
		}
		root := extent{lba: binary.LittleEndian.Uint32(sector[20:]), size: binary.LittleEndian.Uint32(sector[24:])}
		directory, err := readSectors(sectors, partition, root.lba, min(root.sectors(), maxDirectorySectors))
		if err != nil {
			return romdomain.DiscSerial{}, ignoreEnd(err)
		}
		files := xboxDirectory(directory[:min(len(directory), int(root.size))])
		for _, name := range xboxPrograms {
			program, found := files[name]
			if !found || program.size == 0 {
				continue
			}
			serial, err := readXboxProgram(sectors, partition, program)
			if err != nil || serial.Serial != "" {
				// Only an XISO has its game partition at the start.
				serial.XISO = serial.Serial != "" && partition == 0
				return serial, ignoreEnd(err)
			}
		}
		return romdomain.DiscSerial{}, nil
	}
	return romdomain.DiscSerial{}, nil
}

// readXboxProgram reads the serial from the headers of a program on an Xbox disc.
func readXboxProgram(sectors SectorReader, partition uint32, program extent) (romdomain.DiscSerial, error) {
	start := make([]byte, romdomain.ISOSectorBytes)
	if err := sectors.ReadUserData(partition+program.lba, start); err != nil {
		return romdomain.DiscSerial{}, err
	}
	size, ok := romdomain.XboxHeaderBytes(start)
	if !ok {
		return romdomain.DiscSerial{}, nil
	}
	size = min(size, int(program.size))
	headers := start
	if size > len(start) {
		count := uint32((size + romdomain.ISOSectorBytes - 1) / romdomain.ISOSectorBytes)
		var err error
		if headers, err = readSectors(sectors, partition, program.lba, count); err != nil {
			return romdomain.DiscSerial{}, err
		}
	}
	serial, _ := romdomain.SerialFromXboxHeaders(headers[:size])
	return serial, nil
}

// readSectors reads count sectors from lba on, counted from the partition's start.
func readSectors(sectors SectorReader, partition, lba, count uint32) ([]byte, error) {
	content := make([]byte, int(count)*romdomain.ISOSectorBytes)
	for index := range count {
		if err := sectors.ReadUserData(partition+lba+index, content[int(index)*romdomain.ISOSectorBytes:][:romdomain.ISOSectorBytes]); err != nil {
			return nil, err
		}
	}
	return content, nil
}

// xboxDirectory lists the files of an XDVDFS directory by upper-case name. The directory is a
// binary tree of entries, each naming the entries before and after it in four-byte steps; an
// entry does not cross a sector, and the rest of a sector is padding.
func xboxDirectory(directory []byte) map[string]extent {
	const (
		entryBytes     = 14
		directoryFlag  = 0x10
		noEntry        = 0xFFFF
		maxEntriesRead = 4096
	)
	files := map[string]extent{}
	visited := map[int]bool{}
	pending := []int{0}
	for len(pending) > 0 && len(visited) < maxEntriesRead {
		offset := pending[len(pending)-1] * 4
		pending = pending[:len(pending)-1]
		if visited[offset] || offset+entryBytes > len(directory) {
			continue
		}
		visited[offset] = true
		entry := directory[offset:]
		left, right := binary.LittleEndian.Uint16(entry), binary.LittleEndian.Uint16(entry[2:])
		if left == noEntry && right == noEntry {
			continue
		}
		nameLength := int(entry[13])
		if offset+entryBytes+nameLength > len(directory) {
			continue
		}
		if entry[12]&directoryFlag == 0 {
			name := strings.ToUpper(string(entry[entryBytes : entryBytes+nameLength]))
			files[name] = extent{lba: binary.LittleEndian.Uint32(entry[4:]), size: binary.LittleEndian.Uint32(entry[8:])}
		}
		for _, next := range []uint16{left, right} {
			if next != 0 && next != noEntry {
				pending = append(pending, int(next))
			}
		}
	}
	return files
}

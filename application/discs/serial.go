package discs

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// SectorReader reads the user data of a disc's sectors.
type SectorReader interface {
	// ReadUserData reads the 2048 bytes of user data of sector lba into sector.
	ReadUserData(lba uint32, sector []byte) error
}

const (
	// maxDirectorySectors bounds how much of a disc's root directory is read, far more than a
	// game has there.
	maxDirectorySectors = 64
	// rawSectorBytes is a CD sector with its sync pattern, header and error correction.
	rawSectorBytes = 2352
)

// DiscSerial reads the serial a disc carries in its own files, whether it is a CHD, an ISO or
// kept as tracks. A disc without one, a GD-ROM, or a file that is no disc gives the zero value;
// an error means the file could not be read, not that it has no serial.
func (service *Service) DiscSerial(ctx context.Context, romFileID string) (romdomain.DiscSerial, error) {
	romFile, err := service.repository.FindROMFileByID(ctx, romFileID)
	if err != nil || romFile == nil {
		return romdomain.DiscSerial{}, err
	}
	path, start, sectorBytes := romFile.StoragePath, int64(0), int64(0)
	if romFile.Format == romdomain.FormatTracks {
		tracks, err := service.repository.FindDiscTracks(ctx, romFileID)
		if err != nil || len(tracks) == 0 || tracks[0].Audio() || tracks[0].StoragePath == nil {
			return romdomain.DiscSerial{}, err
		}
		path, sectorBytes = *tracks[0].StoragePath, int64(tracks[0].SectorBytes)
		if tracks[0].PregapStored {
			start = int64(tracks[0].Pregap) * sectorBytes
		}
	}
	content, err := service.storage.Open(ctx, path)
	if err != nil {
		return romdomain.DiscSerial{}, err
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return romdomain.DiscSerial{}, err
	}
	var sectors SectorReader
	// dvd tells a disc of 2048-byte sectors that may be an Xbox one, which has no ISO 9660 file
	// system to find its layout by.
	dvd := romFile.Format == romdomain.FormatDVD
	if romFile.Format == romdomain.FormatCHD || dvd {
		var ok bool
		if sectors, ok, err = service.images.Sectors(random, content.Size); err != nil || !ok {
			return romdomain.DiscSerial{}, err
		}
	} else {
		if sectors, err = findSectors(random, start, sectorBytes); err != nil {
			return romdomain.DiscSerial{}, err
		}
		layout, found := sectors.(imageSectors)
		dvd = romFile.Format != romdomain.FormatTracks && (!found || layout.sectorBytes == romdomain.ISOSectorBytes && layout.dataOffset == 0)
		if sectors == nil {
			if !dvd {
				return romdomain.DiscSerial{}, nil
			}
			sectors = imageSectors{image: random, start: start, sectorBytes: romdomain.ISOSectorBytes}
		}
	}
	serial, err := readSerial(sectors)
	if err != nil || serial.Serial != "" || !dvd {
		return serial, err
	}
	return readXboxSerial(sectors)
}

// imageSectors reads the sectors of an image kept as one file.
type imageSectors struct {
	image io.ReaderAt
	// start is where the disc's first sector begins, sectorBytes how long each is, and
	// dataOffset where in it the user data begins.
	start, sectorBytes, dataOffset int64
}

func (sectors imageSectors) ReadUserData(lba uint32, sector []byte) error {
	read, err := sectors.image.ReadAt(sector, sectors.start+int64(lba)*sectors.sectorBytes+sectors.dataOffset)
	if read == len(sector) {
		return nil
	}
	return err
}

// findSectors tells how an image's sectors are laid out from where its ISO 9660 volume
// descriptor is; nil when there is none. sectorBytes is the sector size when known, or 0.
func findSectors(image io.ReaderAt, start, sectorBytes int64) (SectorReader, error) {
	for _, layout := range []imageSectors{
		{sectorBytes: romdomain.ISOSectorBytes},
		{sectorBytes: rawSectorBytes, dataOffset: 16}, // MODE1: after the sync pattern and header
		{sectorBytes: rawSectorBytes, dataOffset: 24}, // MODE2: and the subheader
		{sectorBytes: 2336, dataOffset: 8},            // MODE2 without sync pattern and header
	} {
		if sectorBytes != 0 && layout.sectorBytes != sectorBytes {
			continue
		}
		layout.image, layout.start = image, start
		descriptor := make([]byte, romdomain.ISOSectorBytes)
		if err := layout.ReadUserData(romdomain.VolumeDescriptorSector, descriptor); errors.Is(err, io.EOF) {
			continue
		} else if err != nil {
			return nil, err
		}
		if isVolumeDescriptor(descriptor) {
			return layout, nil
		}
	}
	return nil, nil
}

func isVolumeDescriptor(sector []byte) bool { return sector[0] == 1 && string(sector[1:6]) == "CD001" }

// readSerial finds a disc's serial: in the first sector of a Sega disc, or in the file a
// PlayStation, PlayStation 2 or PSP starts from.
func readSerial(sectors SectorReader) (romdomain.DiscSerial, error) {
	sector := make([]byte, romdomain.ISOSectorBytes)
	if err := sectors.ReadUserData(0, sector); err != nil {
		return romdomain.DiscSerial{}, ignoreEnd(err)
	}
	if serial, ok := romdomain.SerialFromSegaHeader(sector); ok {
		return serial, nil
	}
	if err := sectors.ReadUserData(romdomain.VolumeDescriptorSector, sector); err != nil {
		return romdomain.DiscSerial{}, ignoreEnd(err)
	}
	if !isVolumeDescriptor(sector) {
		return romdomain.DiscSerial{}, nil
	}
	const rootRecord = 156
	root := directoryExtent(sector[rootRecord:])
	for index := range min(root.sectors(), maxDirectorySectors) {
		if err := sectors.ReadUserData(root.lba+index, sector); err != nil {
			return romdomain.DiscSerial{}, ignoreEnd(err)
		}
		for name, file := range directoryRecords(sector) {
			var parse func([]byte) (romdomain.DiscSerial, bool)
			switch name {
			case "SYSTEM.CNF":
				parse = romdomain.SerialFromSystemCNF
			case "UMD_DATA.BIN":
				parse = romdomain.SerialFromUMDData
			default:
				continue
			}
			content := make([]byte, romdomain.ISOSectorBytes)
			if err := sectors.ReadUserData(file.lba, content); err != nil {
				return romdomain.DiscSerial{}, ignoreEnd(err)
			}
			// Both files are a few lines long.
			if serial, ok := parse(content[:min(len(content), int(file.size))]); ok {
				return serial, nil
			}
		}
	}
	return romdomain.DiscSerial{}, nil
}

// ignoreEnd drops the error of reading past a disc's end: one cut short has no serial to read.
func ignoreEnd(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

// extent is where a file or directory of an ISO 9660 disc lies.
type extent struct{ lba, size uint32 }

func (extent extent) sectors() uint32 {
	return uint32((uint64(extent.size) + romdomain.ISOSectorBytes - 1) / romdomain.ISOSectorBytes)
}

// directoryExtent reads where the entry described by record, at least 34 bytes long, lies.
func directoryExtent(record []byte) extent {
	return extent{lba: binary.LittleEndian.Uint32(record[2:]), size: binary.LittleEndian.Uint32(record[10:])}
}

// directoryRecords yields the files in one sector of a directory, by name without version.
func directoryRecords(sector []byte) func(func(string, extent) bool) {
	const nameOffset = 33
	return func(yield func(string, extent) bool) {
		for len(sector) > nameOffset {
			length := int(sector[0])
			// Records do not cross sectors: a zero length means the rest is padding.
			if length <= nameOffset || length > len(sector) {
				return
			}
			nameLength := int(sector[nameOffset-1])
			const directoryFlag = 2
			if nameOffset+nameLength <= length && sector[25]&directoryFlag == 0 {
				name, _, _ := bytes.Cut(sector[nameOffset:nameOffset+nameLength], []byte(";"))
				if !yield(strings.ToUpper(string(name)), directoryExtent(sector)) {
					return
				}
			}
			sector = sector[length:]
		}
	}
}

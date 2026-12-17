package discs

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/lcmps/retroxide/application/fault"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// IsISOImage reports whether a file kept as uploaded is an ISO image: whole 2048-byte sectors,
// with an ISO 9660 or UDF volume descriptor where sector 16 begins, as every data CD and DVD
// (a PlayStation 2 or PSP game's among them) has. A cartridge ROM has no such descriptor.
func (service *Service) IsISOImage(ctx context.Context, romFile romdomain.ROMFile) bool {
	_, ok := service.readISO(ctx, romFile)
	return ok
}

// maxVolumeDescriptors bounds how many sectors of volume descriptors are read, far more than
// any disc has.
const maxVolumeDescriptors = 32

// readISO reports whether a file kept as uploaded is an ISO image (see IsISOImage), and if so
// whether it has a UDF file system.
func (service *Service) readISO(ctx context.Context, romFile romdomain.ROMFile) (udf, ok bool) {
	const descriptorOffset = romdomain.VolumeDescriptorSector * romdomain.ISOSectorBytes
	if romFile.Format != romdomain.FormatFile || romFile.Size <= descriptorOffset || romFile.Size%romdomain.ISOSectorBytes != 0 {
		return false, false
	}
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		slog.WarnContext(ctx, "could not open a stored file", "rom_file_id", romFile.ID, "error", err)
		return false, false
	}
	defer content.Close()
	random, err := readerAt(content)
	if err != nil {
		return false, false
	}
	descriptors := make([]byte, min(int64(maxVolumeDescriptors*romdomain.ISOSectorBytes), int64(romFile.Size)-descriptorOffset))
	read, err := random.ReadAt(descriptors, descriptorOffset)
	if read < 6 {
		return false, false
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, false
	}
	descriptors = descriptors[:read]
	standard := string(descriptors[1:6])
	if standard != "CD001" && standard != "BEA01" {
		return false, false
	}
	return romdomain.VolumeDescriptorsHaveUDF(descriptors), true
}

// ISOMedia returns the CHD an ISO image is compressed to, following romdomain.ISOMedia for the
// platform of its ROM and whether the image has UDF; ok is false for a file that is not an ISO image, or one that is to be a
// DVD when the compressor makes only CDs.
func (service *Service) ISOMedia(ctx context.Context, romFile romdomain.ROMFile) (romdomain.DiscMedia, bool) {
	if service.compressor == nil {
		return "", false
	}
	udf, ok := service.readISO(ctx, romFile)
	if !ok {
		return "", false
	}
	platform, err := service.repository.FindROMFilePlatform(ctx, romFile.ID)
	if err != nil {
		slog.WarnContext(ctx, "could not find a file's platform", "rom_file_id", romFile.ID, "error", err)
		return "", false
	}
	media := romdomain.ISOMedia(platform, int64(romFile.Size), udf)
	if _, ok := service.dvdCompressor(); media == romdomain.MediaDVD && !ok {
		return "", false
	}
	return media, true
}

// ISO writes a single-track MODE1 disc as an ISO image: the 2048 data bytes of each sector. A
// DVD CHD writes the ISO it holds.
func (service *Service) ISO(ctx context.Context, romFile romdomain.ROMFile, out io.Writer) error {
	if romFile.Format == romdomain.FormatDVD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		random, err := readerAt(content)
		if err != nil {
			return err
		}
		return service.images.WriteDVD(ctx, random, content.Size, out)
	}
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return err
	}
	if !romdomain.ISOAvailable(tracks) {
		return fault.Validation("only a disc with a single MODE1 data track can download as an ISO")
	}
	var chd io.ReaderAt
	var chdSize int64
	if romFile.Format == romdomain.FormatCHD {
		content, err := service.storage.Open(ctx, romFile.StoragePath)
		if err != nil {
			return err
		}
		defer content.Close()
		if chd, err = readerAt(content); err != nil {
			return err
		}
		chdSize = content.Size
	}
	writer := out
	if tracks[0].SectorBytes == 2352 {
		writer = &isoWriter{out: out}
	}
	return service.writeTrack(ctx, chd, chdSize, tracks[0], writer)
}

// isoWriter keeps the 2048 user-data bytes of each raw 2352-byte MODE1 sector.
type isoWriter struct {
	out    io.Writer
	sector [2352]byte
	filled int
}

func (writer *isoWriter) Write(data []byte) (int, error) {
	written := len(data)
	for len(data) > 0 {
		copied := copy(writer.sector[writer.filled:], data)
		writer.filled += copied
		data = data[copied:]
		if writer.filled == len(writer.sector) {
			if _, err := writer.out.Write(writer.sector[16:2064]); err != nil {
				return 0, err
			}
			writer.filled = 0
		}
	}
	return written, nil
}

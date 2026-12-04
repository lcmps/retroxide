package rom

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// FileFormat says how a ROM file is stored.
type FileFormat string

const (
	// FormatFile is a single file kept as uploaded (a cartridge ROM, an ISO, an archive).
	FormatFile FileFormat = "file"
	// FormatCHD is a CHD disc image; its tracks are indexed in DiscTracks.
	FormatCHD FileFormat = "chd"
	// FormatTracks is a disc kept as its sheet (CUE or GDI) plus one stored file per track.
	FormatTracks FileFormat = "tracks"
	// FormatDVD is a DVD CHD (made from an ISO image, as chdman createdvd does); its one track
	// in DiscTracks holds the hashes of the ISO it holds. An ISO compressed to a CD CHD is
	// FormatCHD, with one MODE1/2048 track.
	FormatDVD FileFormat = "dvd"
	// FormatPending is a file stored before discs were recognized, not yet inspected.
	FormatPending FileFormat = "pending"
)

// ModeISO is the mode of the one track of an ISO image: its 2048-byte sectors, as they are.
const ModeISO = "ISO"

// ISOSectorBytes is the size of a sector in an ISO image.
const ISOSectorBytes = 2048

// ISOTrack describes an ISO image of size bytes with hash as a disc's one track, so that an ISO
// gets a disc identity and is looked up in disc databases by the ISO's own hashes.
func ISOTrack(size int64, hash ROMHash) DiscTrack {
	return DiscTrack{
		Number: 1, Mode: ModeISO, SectorBytes: ISOSectorBytes, Frames: int(size / ISOSectorBytes),
		Size: size, Hash: hash, Filename: "disc.iso",
	}
}

// DiscMedia is the kind of CHD an ISO image is compressed to.
type DiscMedia string

const (
	// MediaCD is a CD CHD (chdman createcd) whose one MODE1/2048 track is the ISO.
	MediaCD DiscMedia = "cd"
	// MediaDVD is a DVD CHD (chdman createdvd) holding the ISO.
	MediaDVD DiscMedia = "dvd"
)

// CDCapacitySectors is how many 2048-byte sectors an 80-minute CD holds (80 × 60 × 75). An ISO
// image larger than this was never a CD.
const CDCapacitySectors = 80 * 60 * 75

// ISOMedia decides which CHD an ISO image of size bytes from platform becomes, as emulators
// expect them; udf says the image has a UDF file system (see VolumeDescriptorsHaveUDF). A
// PlayStation disc is a CD. A PlayStation 2 disc is a DVD when it has UDF, as every PlayStation
// 2 DVD was mastered with and no PlayStation 2 CD was, or when it is larger than a CD holds; it
// is a CD otherwise (PlayStation 2 games shipped on both, and some DVDs are small). A PSP UMD is
// a DVD whatever its size, as PPSSPP reads only DVD CHDs. Any other ISO is judged as a
// PlayStation 2 one. An ISO with UDF or too large for a CD becomes a DVD even when labelled
// PlayStation: an .iso is labelled so until it is identified, and no PlayStation disc has UDF
// or is that large.
func ISOMedia(platform string, size int64, udf bool) DiscMedia {
	if strings.EqualFold(strings.TrimSpace(platform), "psp") || udf {
		return MediaDVD
	}
	if size > CDCapacitySectors*ISOSectorBytes {
		return MediaDVD
	}
	return MediaCD
}

// VolumeDescriptorSector is the first sector of an ISO image's volume descriptors: ISO 9660's
// (CD001) and, on a disc with UDF, the ECMA-167 volume recognition sequence after them (BEA01,
// NSR02 or NSR03, TEA01).
const VolumeDescriptorSector = 16

// volumeDescriptorKinds are the standard identifiers a descriptor of the sequence carries.
var volumeDescriptorKinds = map[string]bool{
	"CD001": true, "CDW02": true, "BOOT2": true, "BEA01": true, "NSR02": true, "NSR03": true, "TEA01": true,
}

// VolumeDescriptorsHaveUDF reports whether the volume descriptors of an ISO image name a UDF
// file system (NSR02 or NSR03). sectors holds the image's sectors from VolumeDescriptorSector
// on, 2048 bytes each; the sequence ends at the first sector that is not a descriptor.
func VolumeDescriptorsHaveUDF(sectors []byte) bool {
	for offset := 0; offset+6 <= len(sectors); offset += ISOSectorBytes {
		kind := string(sectors[offset+1 : offset+6])
		if kind == "NSR02" || kind == "NSR03" {
			return true
		}
		if !volumeDescriptorKinds[kind] {
			return false
		}
	}
	return false
}

// ISOCDTrack is the one track of a CD CHD made from an ISO image: MODE1/2048 sectors, which
// are the ISO's bytes as they are.
func ISOCDTrack(size int64, hash ROMHash) DiscTrack {
	track := ISOTrack(size, hash)
	track.Mode = "MODE1/2048"
	return track
}

// ISOIdentities are the disc identities an ISO image of size bytes with hash has once
// compressed, as a DVD CHD or as a CD CHD, so the same ISO is recognized in either.
func ISOIdentities(size int64, hash ROMHash) []string {
	return []string{
		DiscIdentity([]DiscTrack{ISOTrack(size, hash)}),
		DiscIdentity([]DiscTrack{ISOCDTrack(size, hash)}),
	}
}

// DiscTrack is one track of a disc: its layout and the hashes of the track file, which are
// what disc databases (such as Redump's) list.
type DiscTrack struct {
	Number int
	// Mode is the track's CUE mode: AUDIO, MODE1/2352, MODE2/2352, and so on.
	Mode string
	// SectorBytes is how many bytes each sector takes in the track file.
	SectorBytes  int
	Frames       int
	Pregap       int
	PregapStored bool
	Postgap      int
	Size         int64
	Hash         ROMHash
	// Filename is the track file's name in the disc's sheet.
	Filename string
	// StoragePath holds the track file while the disc is stored as separate tracks.
	StoragePath *string
}

// Audio reports whether the track is CD audio.
func (track DiscTrack) Audio() bool { return track.Mode == "AUDIO" }

// DiscIdentity is a fingerprint of a disc's contents: the same disc gets the same identity
// whether it arrives as a CUE/BIN set or as a CHD, however the CHD was compressed.
func DiscIdentity(tracks []DiscTrack) string {
	var manifest strings.Builder
	for _, track := range tracks {
		fmt.Fprintf(&manifest, "%d %s %d %s\n", track.Number, track.Mode, track.Size, strings.ToLower(track.Hash.SHA1))
	}
	sum := sha256.Sum256([]byte(manifest.String()))
	return hex.EncodeToString(sum[:])
}

// ISOAvailable reports whether a disc can be written as an ISO image: a single MODE1 data
// track, whose 2048-byte sectors an ISO holds completely. Other discs (with audio tracks, or
// MODE2 sectors such as PlayStation's XA audio and video) would lose data.
func ISOAvailable(tracks []DiscTrack) bool {
	return len(tracks) == 1 && (tracks[0].Mode == "MODE1/2048" || tracks[0].Mode == "MODE1/2352")
}

// PrimaryTrack returns the track that identifies the disc in hash databases: the first data
// track, or the first track of an audio disc.
func PrimaryTrack(tracks []DiscTrack) (DiscTrack, bool) {
	for _, track := range tracks {
		if !track.Audio() {
			return track, true
		}
	}
	if len(tracks) > 0 {
		return tracks[0], true
	}
	return DiscTrack{}, false
}

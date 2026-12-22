package discs

import (
	"context"
	"errors"

	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// ErrKeptAsUpload marks an upload of a disc the library already had, which now holds that disc in
// place of the larger copy kept before. The upload's own error is still ROMAlreadyExists.
var ErrKeptAsUpload = errors.New("the library already had this disc; it is now kept as the uploaded CHD")

func ifTaken(taken bool) error {
	if taken {
		return ErrKeptAsUpload
	}
	return nil
}

// heldISO returns the ISO image kept as uploaded that is track, a disc's only track, if any.
func (service *Service) heldISO(ctx context.Context, track romdomain.DiscTrack) (*romdomain.ROMFile, error) {
	if track.Hash.SHA256 == "" {
		return nil, nil
	}
	file, err := service.repository.FindROMFileBySHA256(ctx, track.Hash.SHA256)
	if err != nil || file == nil || file.Format != romdomain.FormatFile || int64(file.Size) != track.Size {
		return nil, err
	}
	return file, nil
}

// takeOver makes the uploaded CHD the stored form of existing, the same disc kept as tracks or as
// an ISO, so the library does not keep both. It is done only for a CHD that passed its own check
// and is smaller, and whose every track the scan matched to existing's. The disc's ROMs, uploads
// and DAT results stay with existing, which downloads exactly as before.
func (service *Service) takeOver(ctx context.Context, upload romdomain.ROMFile, scan DiscScan, existing romdomain.ROMFile) (bool, error) {
	if scan.Check != romdomain.CHDCheckOK || upload.Size >= existing.Size ||
		existing.Format != romdomain.FormatTracks && existing.Format != romdomain.FormatFile {
		return false, nil
	}
	if compressing, _, running := service.Compressing(); running && compressing == existing.ID {
		return false, nil // the compression replaces it
	}
	replaced := []string{existing.StoragePath}
	var identity *string
	var tracks []romdomain.DiscTrack
	if existing.Format == romdomain.FormatTracks {
		kept, err := service.repository.FindDiscTracks(ctx, existing.ID)
		if err != nil {
			return false, err
		}
		for _, track := range kept {
			if track.StoragePath != nil {
				replaced = append(replaced, *track.StoragePath)
			}
		}
	} else {
		disc := romdomain.DiscIdentity(scan.Tracks)
		identity, tracks = &disc, scan.Tracks
	}
	if err := service.repository.AdoptDiscFile(context.WithoutCancel(ctx), existing.ID, upload.ID, scan.Format, identity, tracks); err != nil {
		return false, err
	}
	service.release(ctx, replaced...)
	service.discChanged(ctx, existing.ID)
	return true, nil
}

package dat

import (
	"context"
	"slices"

	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// identifiedConfidence is a ROM's confidence once named after the DAT game its file matched,
// the same as a metadata match's.
const identifiedConfidence = 95

// romRegionLength is the most a ROM's region holds.
const romRegionLength = 64

// identify names a ROM still known only by its filename after its file was checked: after the
// DAT game it was verified as, or, when its own platform's DAT does not know the file, after the
// game in the one other platform's DAT that does. A ROM edited by hand or named by a metadata
// fetch is left as it is, and so is a file two platforms' DATs know.
func (verifier *Verifier) identify(ctx context.Context, file *VerifiableFile, result Verification) error {
	if file.IdentifiedBy != romdomain.IdentifiedByFilename {
		return nil
	}
	switch result.Status {
	case datdomain.StatusVerified:
		_, err := verifier.rename(ctx, file, file.Platform, result.Game, result.Regions)
		return err
	case datdomain.StatusUnknown, datdomain.StatusNoDAT:
	default:
		return nil
	}
	platform, match, err := verifier.findElsewhere(ctx, file)
	if err != nil {
		return err
	}
	if platform == "" {
		return verifier.identifyBySerial(ctx, file)
	}
	moved, err := verifier.rename(ctx, file, platform, match.GameName, match.Regions)
	if err != nil || !moved {
		return err
	}
	verifier.logger.InfoContext(ctx, "identified a ROM from a DAT", "rom_id", file.ROMID, "from", file.Platform, "platform", platform, "dat_game", match.GameName)
	return verifier.verifyAgain(ctx, file.ROMID)
}

// serialConfidence is a ROM's confidence once named by its disc's serial: the disc is that game,
// though not a dump the DAT knows.
const serialConfidence = 90

// identifyBySerial names a ROM after the game its disc's serial belongs to, for a dump no DAT has
// the hashes of, such as a translation or a bad dump. The serial also tells the platform, so a
// disc filed under another one moves even when its name is not found.
func (verifier *Verifier) identifyBySerial(ctx context.Context, file *VerifiableFile) error {
	if file.Serial == nil || file.Serial.Serial == "" {
		return nil
	}
	// A title's first disc speaks for all of them, so discs that disagree do not move it back
	// and forth.
	ids, err := verifier.repository.ROMFileIDs(ctx, file.ROMID)
	if err != nil || len(ids) == 0 || ids[0] != file.ID {
		return err
	}
	platform := file.Serial.Platform
	active, err := verifier.repository.ActiveDAT(ctx, platform)
	if err != nil {
		return err
	}
	changed, title, regions := false, "", []string(nil)
	if active != nil {
		matches, err := verifier.repository.FindGamesBySerial(ctx, active.ID, romdomain.SerialKey(file.Serial.Serial))
		if err != nil {
			return err
		}
		title, regions = agreed(matches)
	}
	if title != "" {
		changed, err = verifier.repository.IdentifyROMFromDAT(ctx, file.ROMID, DATIdentity{
			Platform: platform, Title: title, Region: regionOf(regions), Confidence: serialConfidence,
		})
	} else if platform != file.Platform {
		changed, err = verifier.repository.MoveGuessedROM(ctx, file.ROMID, platform)
	}
	if err != nil || !changed {
		return err
	}
	verifier.logger.InfoContext(ctx, "identified a ROM from its disc's serial", "rom_id", file.ROMID, "serial", file.Serial.Serial, "from", file.Platform, "platform", platform, "title", title)
	if platform == file.Platform {
		return nil
	}
	return verifier.verifyAgain(ctx, file.ROMID)
}

// agreed returns the title the games sharing a serial have in common, such as a game's discs and
// revisions, and their regions when those agree too. Demos and the like do not count when a
// finished game has the serial. Games that differ, as a few serials were used twice, give none.
func agreed(matches []Match) (string, []string) {
	if finished := slices.DeleteFunc(slices.Clone(matches), func(match Match) bool { return len(match.GameFlags) > 0 }); len(finished) > 0 {
		matches = finished
	}
	if len(matches) == 0 {
		return "", nil
	}
	title, regions := datdomain.PlainTitle(matches[0].GameName), matches[0].Regions
	for _, match := range matches[1:] {
		if datdomain.PlainTitle(match.GameName) != title {
			return "", nil
		}
		if !slices.Equal(match.Regions, regions) {
			regions = nil
		}
	}
	return title, regions
}

// verifyAgain checks every file of a ROM again, now against its new platform's DAT.
func (verifier *Verifier) verifyAgain(ctx context.Context, romID string) error {
	ids, err := verifier.repository.ROMFileIDs(ctx, romID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := verifier.Verify(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// findElsewhere looks the file up in every other platform's active DAT, by its SHA-1 with and
// without a header or, for a disc, its first data track's. It returns the platform and the game
// when exactly one platform's DAT knows the file, and "" otherwise.
func (verifier *Verifier) findElsewhere(ctx context.Context, file *VerifiableFile) (string, Match, error) {
	var hashes []string
	if len(file.Tracks) > 0 {
		hashes = append(hashes, firstDataTrack(file.Tracks).SHA1)
	} else {
		hashes = append(hashes, file.SHA1)
		if file.HeaderlessSHA1 != "" && file.HeaderlessSHA1 != file.SHA1 {
			hashes = append(hashes, file.HeaderlessSHA1)
		}
	}
	files, err := verifier.repository.ListDATFiles(ctx)
	if err != nil {
		return "", Match{}, err
	}
	platform, found := "", Match{}
	for _, dat := range files {
		if dat.State != datdomain.StateActive || dat.Platform == file.Platform {
			continue
		}
		matches, err := verifier.repository.FindEntriesBySHA1(ctx, dat.ID, hashes)
		if err != nil {
			return "", Match{}, err
		}
		if len(matches) == 0 {
			continue
		}
		if platform != "" && platform != dat.Platform {
			return "", Match{}, nil
		}
		platform, found = dat.Platform, pick(matches)
	}
	return platform, found, nil
}

// rename names the file's ROM after game on platform, reporting whether it changed.
func (verifier *Verifier) rename(ctx context.Context, file *VerifiableFile, platform, game string, regions []string) (bool, error) {
	if game == "" {
		return false, nil
	}
	return verifier.repository.IdentifyROMFromDAT(ctx, file.ROMID, DATIdentity{
		Platform: platform, Title: datdomain.PlainTitle(game), Region: regionOf(regions), Confidence: identifiedConfidence,
	})
}

// regionOf joins a game's regions as a ROM's region, leaving out those that do not fit.
func regionOf(regions []string) string {
	joined := ""
	for _, region := range regions {
		next := region
		if joined != "" {
			next = joined + ", " + region
		}
		if len(next) > romRegionLength {
			break
		}
		joined = next
	}
	return joined
}

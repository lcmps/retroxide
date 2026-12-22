package dat

import (
	"context"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/rom"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// VerifyPageSize is how many files VerifyPlatform loads at a time.
const VerifyPageSize = 200

// Storage opens stored files, to hash a file without its header.
type Storage interface {
	Open(ctx context.Context, storagePath string) (rom.StoredContent, error)
}

// SerialReader reads the serial a disc carries in its own files; the zero value when it has none.
type SerialReader interface {
	DiscSerial(ctx context.Context, romFileID string) (romdomain.DiscSerial, error)
}

// unsupportedExtensions are formats stored compressed, whose hash is not the dump's.
var unsupportedExtensions = map[string]bool{".cso": true, ".rvz": true, ".pbp": true, ".wbfs": true, ".zip": true, ".7z": true}

// Verifier checks ROM files against their platform's active DAT and stores what it found.
type Verifier struct {
	repository Repository
	storage    Storage
	events     audit.Recorder
	// missing is told of a platform without a DAT, so one can be fetched.
	missing func(ctx context.Context, platform string)
	// serials reads discs' serials; without it discs are identified by their hashes only.
	serials SerialReader
	now     func() time.Time
	logger  *slog.Logger
}

func NewVerifier(repository Repository, storage Storage, logger *slog.Logger) *Verifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &Verifier{repository: repository, storage: storage, now: time.Now, logger: logger}
}

// WithAudit records a ROM file found to be a bad dump.
func (verifier *Verifier) WithAudit(recorder audit.Recorder) *Verifier {
	verifier.events = recorder
	return verifier
}

// OnMissingDAT calls missing when a file's platform has no DAT.
func (verifier *Verifier) OnMissingDAT(missing func(ctx context.Context, platform string)) *Verifier {
	verifier.missing = missing
	return verifier
}

// WithSerials identifies discs no DAT has the hashes of by their serials, read by serials.
func (verifier *Verifier) WithSerials(serials SerialReader) *Verifier {
	verifier.serials = serials
	return verifier
}

// Verify checks one ROM file. A file without a ROM, such as a BIOS, is left alone.
func (verifier *Verifier) Verify(ctx context.Context, romFileID string) error {
	return verifier.verify(ctx, romFileID, nil)
}

// verify is Verify, taking what it reads of the file's content from ahead when that was read
// from the file as it is now.
func (verifier *Verifier) verify(ctx context.Context, romFileID string, ahead *readAhead) error {
	file, err := verifier.repository.VerifiableFile(ctx, romFileID)
	if err != nil || file == nil {
		return err
	}
	result := Verification{ROMFileID: file.ID, At: verifier.now()}
	verifier.readSerial(ctx, file, &result, ahead)
	active, err := verifier.repository.ActiveDAT(ctx, file.Platform)
	if err != nil {
		return err
	}
	switch {
	case active == nil:
		result.Status = datdomain.StatusNoDAT
		if verifier.missing != nil {
			verifier.missing(ctx, file.Platform)
		}
	case unsupported(file):
		result.Status, result.DATFileID = datdomain.StatusUnsupported, active.ID
	default:
		result.DATFileID = active.ID
		if err := verifier.headerless(ctx, file, &result, ahead); err != nil {
			return err
		}
		if len(file.Tracks) > 0 {
			err = verifier.matchDisc(ctx, *active, file, &result)
		} else {
			err = verifier.matchFile(ctx, active.ID, file, &result)
		}
		if err != nil {
			return err
		}
	}
	if err := verifier.repository.SaveVerification(ctx, result); err != nil {
		return err
	}
	verifier.reportBadDump(ctx, file, result)
	return verifier.identify(ctx, file, result)
}

// VerifyUnchecked checks every ROM file never checked against a DAT, such as files stored before
// DAT checks existed, a page at a time, until done or ctx ends. A file without a DAT for its
// platform is marked so (and its DAT asked for), so it is not checked again until one arrives. A
// file that cannot be checked is logged, skipped, and tried again next time.
func (verifier *Verifier) VerifyUnchecked(ctx context.Context) (int, error) {
	return verifier.verifyPages(ctx, func(after string) ([]string, error) {
		return verifier.repository.UncheckedROMFiles(ctx, after, VerifyPageSize)
	})
}

// VerifyPlatform checks every ROM file of platform, a page at a time, until done or ctx ends.
// A file that cannot be checked is logged and skipped.
func (verifier *Verifier) VerifyPlatform(ctx context.Context, platform string) (int, error) {
	return verifier.verifyPages(ctx, func(after string) ([]string, error) {
		return verifier.repository.ROMFilesForPlatform(ctx, platform, after, VerifyPageSize)
	})
}

// verifyPages checks the files page returns, a page at a time, each page after the last ID of
// the one before. The files' content is read ahead, several at a time, while the checks go one
// at a time in order: one check can rename a game, or move it to another platform, and check its
// other discs again.
func (verifier *Verifier) verifyPages(ctx context.Context, page func(after string) ([]string, error)) (int, error) {
	verified, after := 0, ""
	for {
		ids, err := page(after)
		if err != nil || len(ids) == 0 {
			return verified, err
		}
		count, err := verifier.verifyPage(ctx, ids)
		verified += count
		if err != nil {
			return verified, err
		}
		after = ids[len(ids)-1]
	}
}

// verifyPage checks the files ids names, in order, and returns how many it checked.
func (verifier *Verifier) verifyPage(ctx context.Context, ids []string) (int, error) {
	readings, stop := verifier.readAheadOf(ctx, ids)
	defer stop()
	verified := 0
	for index, id := range ids {
		ahead := <-readings[index]
		if err := ctx.Err(); err != nil {
			return verified, err
		}
		if err := verifier.verify(ctx, id, ahead); err != nil {
			if ctx.Err() != nil {
				return verified, ctx.Err()
			}
			verifier.logger.WarnContext(ctx, "could not verify a ROM file", "rom_file_id", id, "error", err)
			continue
		}
		verified++
	}
	return verified, nil
}

// firstDataTrack is a disc's first track that is not audio, or its first track.
func firstDataTrack(tracks []Track) Track {
	for _, track := range tracks {
		if !strings.EqualFold(track.Mode, "AUDIO") {
			return track
		}
	}
	return tracks[0]
}

func unsupported(file *VerifiableFile) bool {
	if file.Format != string(romdomain.FormatFile) && file.Format != string(romdomain.FormatPending) && file.Format != "" {
		return false
	}
	return unsupportedExtensions[strings.ToLower(path.Ext(file.Filename))]
}

// imageExtensions are the names of disc images kept as one file. A cartridge may be a .bin too;
// it is found to be no disc by reading a few sectors, once.
var imageExtensions = map[string]bool{".iso": true, ".img": true, ".bin": true}

// readSerial reads a disc's serial, once. One that cannot be read now, such as on storage that is
// offline, is read at the next check.
func (verifier *Verifier) readSerial(ctx context.Context, file *VerifiableFile, result *Verification, ahead *readAhead) {
	if !verifier.needsSerial(file) {
		return
	}
	var serial romdomain.DiscSerial
	var err error
	if ahead.fits(file) && ahead.serialRead {
		serial, err = ahead.serial, ahead.serialErr
	} else {
		serial, err = verifier.serials.DiscSerial(ctx, file.ID)
	}
	if err != nil {
		verifier.logger.WarnContext(ctx, "could not read a disc's serial", "rom_file_id", file.ID, "error", err)
		return
	}
	file.Serial, result.Serial = &serial, &serial
}

// headerless hashes a file of a header platform without its header, once. A file without a
// header stores its own hashes, so it is not read again.
func (verifier *Verifier) headerless(ctx context.Context, file *VerifiableFile, result *Verification, ahead *readAhead) error {
	if !verifier.needsHeaderless(file) {
		return nil
	}
	var hash romdomain.HeaderlessHash
	var err error
	if ahead.fits(file) && ahead.hashed {
		hash, err = ahead.hash, ahead.hashErr
	} else {
		hash, err = verifier.hashHeaderless(ctx, file)
	}
	if err != nil {
		return err
	}
	if hash.Skipped == 0 {
		hash.SHA1, hash.CRC32 = file.SHA1, file.CRC32
	}
	file.HeaderlessSHA1, file.HeaderlessCRC32 = hash.SHA1, hash.CRC32
	result.HeaderlessSHA1, result.HeaderlessCRC32 = hash.SHA1, hash.CRC32
	return nil
}

// matchFile matches a cartridge, or a disc image kept as one file, by its hashes: SHA-1, then
// SHA-1 without its header, then CRC32 and size, with and without the header.
func (verifier *Verifier) matchFile(ctx context.Context, datID int64, file *VerifiableFile, result *Verification) error {
	matches, err := verifier.repository.FindEntriesBySHA1(ctx, datID, []string{file.SHA1})
	if err == nil && len(matches) == 0 && file.HeaderlessSHA1 != "" && file.HeaderlessSHA1 != file.SHA1 {
		matches, err = verifier.repository.FindEntriesBySHA1(ctx, datID, []string{file.HeaderlessSHA1})
	}
	if err == nil && len(matches) == 0 {
		matches, err = verifier.repository.FindEntriesByCRC(ctx, datID, file.CRC32, file.Size)
	}
	if header := int64(romdomain.HeaderLength(file.Platform)); err == nil && len(matches) == 0 && header > 0 &&
		file.HeaderlessCRC32 != "" && file.HeaderlessSHA1 != file.SHA1 {
		matches, err = verifier.repository.FindEntriesByCRC(ctx, datID, file.HeaderlessCRC32, file.Size-header)
	}
	if err != nil {
		return err
	}
	if len(matches) == 0 {
		result.Status = datdomain.StatusUnknown
		return nil
	}
	best := pick(matches)
	result.Status, result.Game, result.Flags = datdomain.StatusVerified, best.GameName, flagsOf(best)
	result.Regions = best.Regions
	return nil
}

// matchDisc matches a disc's tracks. A DAT listing only first tracks is matched by the first
// data track; one listing every track must match them all, with no track left over.
func (verifier *Verifier) matchDisc(ctx context.Context, active File, file *VerifiableFile, result *Verification) error {
	result.Status = datdomain.StatusUnknown
	if active.Tracks == datdomain.TracksFirst {
		matches, err := verifier.repository.FindEntriesBySHA1(ctx, active.ID, []string{firstDataTrack(file.Tracks).SHA1})
		if err != nil || len(matches) == 0 {
			return err
		}
		best := pick(matches)
		result.Status, result.Game, result.Flags = datdomain.StatusVerified, best.GameName, flagsOf(best)
		result.Regions = best.Regions
		return nil
	}

	hashes := make([]string, len(file.Tracks))
	for index, track := range file.Tracks {
		hashes[index] = track.SHA1
	}
	matches, err := verifier.repository.FindEntriesBySHA1(ctx, active.ID, hashes)
	if err != nil || len(matches) == 0 {
		return err
	}
	// Each game some track matched: verified when its files are exactly the tracks.
	type candidate struct {
		match   Match
		matched int
		whole   bool
		bad     bool
	}
	var candidates []candidate
	seen := map[int64]bool{}
	for _, match := range matches {
		if seen[match.GameID] {
			continue
		}
		seen[match.GameID] = true
		entries, err := verifier.repository.GameEntries(ctx, match.GameID)
		if err != nil {
			return err
		}
		current := candidate{match: match}
		total := 0
		for _, entry := range entries {
			if datdomain.IsSheet(entry.Name) {
				continue
			}
			total++
			if slices.Contains(hashes, entry.SHA1) {
				current.matched++
				current.bad = current.bad || entry.Bad
			}
		}
		current.whole = current.matched == total && total == len(file.Tracks)
		candidates = append(candidates, current)
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		switch {
		case a.whole != b.whole:
			if a.whole {
				return -1
			}
			return 1
		case a.matched != b.matched:
			return b.matched - a.matched
		}
		return compareMatches(a.match, b.match)
	})
	best := candidates[0]
	result.Game, result.Flags = best.match.GameName, slices.Clone(best.match.GameFlags)
	result.Regions = best.match.Regions
	if best.bad && !slices.Contains(result.Flags, datdomain.FlagBad) {
		result.Flags = append(result.Flags, datdomain.FlagBad)
		slices.Sort(result.Flags)
	}
	if best.whole {
		result.Status = datdomain.StatusVerified
	} else {
		result.Status = datdomain.StatusMismatch
	}
	return nil
}

// pick chooses among games sharing a hash: one without flags, then the shortest name, then by
// name, so the same file always gets the same game.
func pick(matches []Match) Match {
	return slices.MinFunc(matches, compareMatches)
}

func compareMatches(a, b Match) int {
	switch {
	case (len(a.GameFlags) == 0) != (len(b.GameFlags) == 0):
		if len(a.GameFlags) == 0 {
			return -1
		}
		return 1
	case len(a.GameName) != len(b.GameName):
		return len(a.GameName) - len(b.GameName)
	}
	return strings.Compare(a.GameName, b.GameName)
}

func flagsOf(match Match) []datdomain.Flag {
	flags := slices.Clone(match.GameFlags)
	if match.Entry.Bad && !slices.Contains(flags, datdomain.FlagBad) {
		flags = append(flags, datdomain.FlagBad)
		slices.Sort(flags)
	}
	return flags
}

func isBadDump(status datdomain.Status, flags []datdomain.Flag) bool {
	return status == datdomain.StatusMismatch || (status == datdomain.StatusVerified && slices.Contains(flags, datdomain.FlagBad))
}

// reportBadDump records rom.bad_dump when a file becomes a bad dump, or a different one; never
// again for the same result, so checking a file again stays quiet.
func (verifier *Verifier) reportBadDump(ctx context.Context, file *VerifiableFile, result Verification) {
	if verifier.events == nil || !isBadDump(result.Status, result.Flags) {
		return
	}
	if isBadDump(file.Status, file.Flags) && file.Status == result.Status && file.Game == result.Game {
		return
	}
	flags := make([]string, len(result.Flags))
	for index, flag := range result.Flags {
		flags[index] = string(flag)
	}
	verifier.events.Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionROMBadDump,
		TargetType: auditdomain.TargetROM, TargetID: file.ROMID, TargetName: file.ROMTitle,
		Details: map[string]any{"status": string(result.Status), "dat_game": result.Game, "flags": flags, "rom_file_id": file.ID, "platform": file.Platform},
	})
}

package rom

import (
	"context"
	"errors"
	"fmt"
	"github.com/lcmps/retroxide/application/audit"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"strings"

	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

type Service struct {
	repository     Repository
	storage        Storage
	audit          Audit
	scraper        Scraper
	thumbnailer    Thumbnailer
	thumbnailSlots chan struct{}
	discs          Discs
	wakeCompressor func()
	images         ImageSigner
	events         audit.Recorder
	verifications  Verifications
	datCheck       func(ctx context.Context, romFileID string) error
	queueCHDCheck  func(ctx context.Context, romFileID string)
	queueCHDRepair func(ctx context.Context, romFileID string) error
	// coverOptions keeps the covers last listed for a few ROMs, to show and choose from.
	coverOptions  coverOptionCache
	detailContext DetailContext
}

// WithDetailContext shows, on a ROM's details, who added it (to anyone else) and which of the
// requester's shelves it is on.
func (service *Service) WithDetailContext(context DetailContext) *Service {
	service.detailContext = context
	return service
}

// Verifications reads the last checks of files against their platform's DAT.
type Verifications interface {
	FileVerifications(ctx context.Context, romFileIDs []string) (map[string]FileVerification, error)
}

// WithVerifications shows each ROM's check against its platform's DAT in its details.
func (service *Service) WithVerifications(verifications Verifications) *Service {
	service.verifications = verifications
	return service
}

// WithCHDCheck queues a check of each CHD not checked against its own hashes yet, such as those
// stored before such checks existed, when a ROM's metadata is fetched on request. The check reads
// the whole file, so it runs as a job.
func (service *Service) WithCHDCheck(queue func(ctx context.Context, romFileID string)) *Service {
	service.queueCHDCheck = queue
	return service
}

// WithDATCheck checks a ROM's file against its platform's DAT when its metadata is fetched on
// request and the file is not yet verified, so files never checked, or checked before their DAT
// arrived, are not left so. The check may rename the ROM or move it to the DAT's platform.
func (service *Service) WithDATCheck(check func(ctx context.Context, romFileID string) error) *Service {
	service.datCheck = check
	return service
}

// WithAudit records changes to ROMs with recorder. Downloads are not recorded here.
func (service *Service) WithAudit(recorder audit.Recorder) *Service {
	service.events = audit.OrNop(recorder)
	return service
}

// record records action, done by requester to the ROM with romID and title.
func (service *Service) record(ctx context.Context, requester identity.Requester, action, romID, title string, details map[string]any) {
	audit.OrNop(service.events).Record(ctx, audit.By(requester, auditdomain.Event{
		Action: action, TargetType: auditdomain.TargetROM, TargetID: romID, TargetName: title, Details: details,
	}))
}

// WithImageLinks signs image URLs so browsers can load them with plain <img> tags.
func (service *Service) WithImageLinks(images ImageSigner) *Service {
	service.images = images
	return service
}

// WithDiscs lets discs download in their other formats and be compressed; wake starts the
// background compressor after a request.
func (service *Service) WithDiscs(discs Discs, wake func()) *Service {
	service.discs, service.wakeCompressor = discs, wake
	return service
}

const scrapedConfidence = 95

func NewService(repository Repository, storage Storage, audit Audit, scraper Scraper) *Service {
	return &Service{repository: repository, storage: storage, audit: audit, scraper: scraper}
}

func (service *Service) List(ctx context.Context, requester identity.Requester, request ListRequest) (ROMListResponseDTO, error) {
	return NewListROMService(service.repository).WithImageLinks(service.images).List(ctx, requester, request)
}

func (service *Service) Get(ctx context.Context, requester identity.Requester, romID string) (ROMDetailDTO, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	return service.detail(ctx, requester, *rom)
}

func (service *Service) Update(ctx context.Context, requester identity.Requester, romID string, input UpdateROMRequest) (ROMDetailDTO, error) {
	if err := ValidateUpdate(input.Title, input.Platform, input.Region, input.Version); err != nil {
		return ROMDetailDTO{}, err
	}
	if err := ValidateDetails(input.Publisher, input.ReleaseYear, input.Genre, input.Description); err != nil {
		return ROMDetailDTO{}, err
	}
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	before := rom.Identity
	title := strings.TrimSpace(input.Title)
	platform := normalizePlatform(input.Platform)
	// A hand-corrected title or platform is final: scrapes only fill in inferred values.
	if title != rom.Identity.Title || !strings.EqualFold(platform, rom.Identity.Platform) {
		rom.Identity.IdentifiedBy = romdomain.IdentifiedByManual
		rom.Identity.Confidence = 100
	}
	rom.Identity.Title = title
	rom.Identity.Platform = platform
	rom.Identity.Region = optionalUnlessWhitespace(input.Region)
	rom.Identity.Version = optionalUnlessWhitespace(input.Version)
	for _, field := range []struct {
		input  *string
		target **string
	}{
		{input.Publisher, &rom.Identity.Publisher},
		{input.ReleaseYear, &rom.Identity.ReleaseYear},
		{input.Genre, &rom.Identity.Genre},
		{input.Description, &rom.Identity.Description},
	} {
		if field.input != nil {
			*field.target = optionalUnlessWhitespace(field.input)
		}
	}
	if err := service.repository.UpdateROM(ctx, *rom); err != nil {
		return ROMDetailDTO{}, err
	}
	if fields := changedIdentityFields(before, rom.Identity); len(fields) > 0 {
		service.record(ctx, requester, auditdomain.ActionROMUpdated, rom.ID, before.Title, map[string]any{"fields": fields})
	}
	return service.detail(ctx, requester, *rom)
}

// changedIdentityFields names the editable fields that differ between before and after.
func changedIdentityFields(before, after romdomain.ROMIdentity) []string {
	var fields []string
	for _, field := range []struct {
		name          string
		before, after string
	}{
		{"title", before.Title, after.Title},
		{"platform", before.Platform, after.Platform},
		{"region", derefOrEmpty(before.Region), derefOrEmpty(after.Region)},
		{"version", derefOrEmpty(before.Version), derefOrEmpty(after.Version)},
		{"publisher", derefOrEmpty(before.Publisher), derefOrEmpty(after.Publisher)},
		{"release_year", derefOrEmpty(before.ReleaseYear), derefOrEmpty(after.ReleaseYear)},
		{"genre", derefOrEmpty(before.Genre), derefOrEmpty(after.Genre)},
		{"description", derefOrEmpty(before.Description), derefOrEmpty(after.Description)},
	} {
		if field.before != field.after {
			fields = append(fields, field.name)
		}
	}
	return fields
}

func (service *Service) Delete(ctx context.Context, requester identity.Requester, romID string) error {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return err
	}
	if err := service.repository.HardDeleteROM(ctx, romID, service.deleteStoredFile(ctx)); err != nil {
		return err
	}
	service.record(ctx, requester, auditdomain.ActionROMDeleted, romID, rom.Identity.Title, map[string]any{"platform": rom.Identity.Platform})
	return nil
}

// deleteStoredFile returns the callback a deletion runs, once committed, for each file nothing
// references any more. A file left behind is reclaimed by the storage sweep.
func (service *Service) deleteStoredFile(ctx context.Context) func(string) error {
	return func(path string) error {
		if err := service.storage.Delete(context.WithoutCancel(ctx), path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.WarnContext(ctx, "could not delete stored file; the storage sweep will reclaim it", "path", path, "error", err)
		}
		return nil
	}
}

// Download downloads a ROM in its first format: the one it was uploaded in, or every disc of a
// title in one zip.
func (service *Service) Download(ctx context.Context, requester identity.Requester, romID string) (DownloadOutput, error) {
	return service.DownloadAs(ctx, requester, romID, "", 0)
}

// DownloadAs downloads a ROM in format, one of those its details list (empty for the first). For
// a title of several discs, disc picks the disc (0 for none), and format "all", the default
// without a disc, is a zip of every disc.
func (service *Service) DownloadAs(ctx context.Context, requester identity.Requester, romID string, format DownloadFormat, disc int) (DownloadOutput, error) {
	rom, subjects, err := service.downloadSubjects(ctx, requester, romID)
	if err != nil {
		return DownloadOutput{}, err
	}
	chosen, option, err := chooseDownload(subjects, format, disc)
	if err != nil {
		return DownloadOutput{}, err
	}
	primary := primaryDisc(*rom, subjects)
	audited := primary
	if chosen != nil {
		audited = *chosen
	}
	served := func(ctx context.Context, bytesSent int64) {
		if service.audit != nil {
			service.audit.DownloadServed(ctx, rom.ID, audited.file.ID, audited.file.Hash.SHA256, uint64(max(bytesSent, 0)))
		}
	}
	if chosen == nil {
		if service.discs == nil {
			return DownloadOutput{}, fault.Validation("this server cannot archive discs")
		}
		title := downloadTitle(*rom, optionalFilename(primary.disc))
		archived := make([]romdomain.ArchiveDisc, len(subjects))
		for index, subject := range subjects {
			archived[index] = romdomain.ArchiveDisc{
				ROMFile: subject.file, Name: strings.TrimSuffix(subject.filename, path.Ext(subject.filename)),
				Filename: subject.filename, AsTracks: subject.options[0].Format == DownloadTracks,
			}
		}
		return DownloadOutput{
			Filename: title + option.Extension, MIMEType: "application/zip", SHA256: primary.file.Hash.SHA256, Served: served,
			Archive: func(out io.Writer) error {
				return service.discs.ArchiveDiscs(context.WithoutCancel(ctx), title, archived, out)
			},
		}, nil
	}
	romFile := chosen.file
	base := strings.TrimSuffix(chosen.filename, path.Ext(chosen.filename))
	switch option.Format {
	case DownloadTracks:
		return DownloadOutput{
			Filename: base + option.Extension, MIMEType: "application/zip", SHA256: romFile.Hash.SHA256, Served: served,
			Archive: func(out io.Writer) error {
				return service.discs.Archive(context.WithoutCancel(ctx), romFile, base, out)
			},
		}, nil
	case DownloadISO:
		return DownloadOutput{
			Filename: base + option.Extension, MIMEType: "application/octet-stream", SHA256: romFile.Hash.SHA256, Served: served,
			Archive: func(out io.Writer) error { return service.discs.ISO(context.WithoutCancel(ctx), romFile, out) },
		}, nil
	}
	content, err := service.storage.Open(ctx, romFile.StoragePath)
	if err != nil {
		return DownloadOutput{}, err
	}
	return DownloadOutput{
		Filename: base + option.Extension, MIMEType: "application/octet-stream", SHA256: romFile.Hash.SHA256,
		Content: content, Served: served,
	}, nil
}

// discSubject is a disc of a ROM with what a download of it needs.
type discSubject struct {
	disc   romdomain.ROMDisc
	file   romdomain.ROMFile
	tracks []romdomain.DiscTrack
	// filename is the name the disc downloads as in the format it was uploaded in.
	filename string
	options  []DownloadOptionDTO
}

// downloadSubjects loads an accessible ROM and its discs in number order.
func (service *Service) downloadSubjects(ctx context.Context, requester identity.Requester, romID string) (*romdomain.ROM, []discSubject, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return nil, nil, err
	}
	subjects, err := service.loadDiscs(ctx, *rom)
	if err != nil {
		return nil, nil, err
	}
	return rom, subjects, nil
}

func (service *Service) loadDiscs(ctx context.Context, rom romdomain.ROM) ([]discSubject, error) {
	discs, err := service.repository.FindROMDiscs(ctx, rom.ID)
	if err != nil {
		return nil, err
	}
	if len(discs) == 0 {
		discs = []romdomain.ROMDisc{{ROMID: rom.ID, ROMFileID: rom.ROMFileID, Number: 1}}
	}
	// One query for every disc's file and one for their tracks, however many discs a title has.
	ids := make([]string, len(discs))
	for index, disc := range discs {
		ids[index] = disc.ROMFileID
	}
	files, err := service.repository.FindROMFilesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	tracksByFile, err := service.repository.FindDiscTracksByFileIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	subjects := make([]discSubject, len(discs))
	for index, disc := range discs {
		romFile, ok := files[disc.ROMFileID]
		if !ok {
			return nil, fault.Internal(fmt.Errorf("rom_file %s not found", disc.ROMFileID))
		}
		tracks := tracksByFile[romFile.ID]
		filename := discDownloadName(rom, disc, len(discs))
		subjects[index] = discSubject{
			disc: disc, file: romFile, tracks: tracks, filename: filename,
			options: service.downloadOptions(romFile, tracks, filename),
		}
	}
	return subjects, nil
}

// primaryDisc is the disc whose file the ROM carries: the first, unless the ROM says otherwise.
func primaryDisc(rom romdomain.ROM, subjects []discSubject) discSubject {
	for _, subject := range subjects {
		if subject.file.ID == rom.ROMFileID {
			return subject
		}
	}
	return subjects[0]
}

// chooseDownload picks what a request downloads: nil for every disc of a title, or a disc and
// one of its formats. Without a disc number, a title of several discs offers only "all" and a
// single disc is the one asked for.
func chooseDownload(subjects []discSubject, format DownloadFormat, number int) (*discSubject, DownloadOptionDTO, error) {
	if number == 0 {
		if len(subjects) > 1 {
			if format == "" || format == DownloadAll {
				return nil, DownloadOptionDTO{Format: DownloadAll, Extension: ".zip"}, nil
			}
			return nil, DownloadOptionDTO{}, fault.Validation(fmt.Sprintf("choose a disc to download as %q", format))
		}
		number = subjects[0].disc.Number
	}
	for index := range subjects {
		if subjects[index].disc.Number != number {
			continue
		}
		option, err := pickDownload(subjects[index].options, format)
		if err != nil {
			return nil, DownloadOptionDTO{}, err
		}
		return &subjects[index], option, nil
	}
	return nil, DownloadOptionDTO{}, fault.NotFound()
}

// pickDownload returns the option for format, or the first for an empty format.
func pickDownload(options []DownloadOptionDTO, format DownloadFormat) (DownloadOptionDTO, error) {
	if format == "" {
		return options[0], nil
	}
	for _, option := range options {
		if option.Format == format {
			return option, nil
		}
	}
	return DownloadOptionDTO{}, fault.Validation(fmt.Sprintf("this ROM does not download as %q", format))
}

// downloadOptions lists the formats a disc downloads in, the one it was uploaded in first.
func (service *Service) downloadOptions(romFile romdomain.ROMFile, tracks []romdomain.DiscTrack, filename string) []DownloadOptionDTO {
	extension := path.Ext(filename)
	if romFile.Format == romdomain.FormatDVD && service.discs != nil {
		iso := DownloadOptionDTO{Format: DownloadISO, Extension: ".iso"}
		chd := DownloadOptionDTO{Format: DownloadCHD, Extension: ".chd"}
		if strings.EqualFold(extension, ".chd") { // uploaded as a CHD
			return []DownloadOptionDTO{chd, iso}
		}
		return []DownloadOptionDTO{iso, chd} // uploaded as an ISO, compressed since
	}
	if (romFile.Format != romdomain.FormatCHD && romFile.Format != romdomain.FormatTracks) || service.discs == nil {
		return []DownloadOptionDTO{{Format: DownloadFile, Extension: extension}}
	}
	zip := DownloadOptionDTO{Format: DownloadTracks, Extension: ".zip", Sheet: "cue"}
	for _, track := range tracks {
		if strings.EqualFold(path.Ext(track.Filename), ".raw") {
			zip.Sheet = "gdi" // GDI discs name their audio tracks .raw
		}
	}
	if strings.EqualFold(extension, ".gdi") {
		zip.Sheet = "gdi"
	}
	chd := DownloadOptionDTO{Format: DownloadCHD, Extension: ".chd"}
	var options []DownloadOptionDTO
	switch {
	case romFile.Format == romdomain.FormatTracks:
		options = []DownloadOptionDTO{zip}
	case romFile.SheetPath != nil: // uploaded as tracks, compressed since
		options = []DownloadOptionDTO{zip, chd}
	default: // uploaded as a CHD
		options = []DownloadOptionDTO{chd, zip}
	}
	if romdomain.ISOAvailable(tracks) {
		iso := DownloadOptionDTO{Format: DownloadISO, Extension: ".iso"}
		if romFile.SheetPath == nil && strings.EqualFold(extension, ".iso") {
			// Uploaded as an ISO and compressed since: the ISO comes first.
			return append([]DownloadOptionDTO{iso}, options...)
		}
		options = append(options, iso)
	}
	return options
}

// RequestCompression asks for a disc kept as tracks to be compressed to CHD in the background.
// disc picks the disc; without one, every disc of a title that can compress is requested.
func (service *Service) RequestCompression(ctx context.Context, requester identity.Requester, romID string, disc int) (ROMDetailDTO, error) {
	rom, subjects, err := service.downloadSubjects(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	if service.discs == nil {
		return ROMDetailDTO{}, fault.Validation("only discs can be compressed")
	}
	var requested []discSubject
	switch {
	case disc != 0:
		found := false
		for _, subject := range subjects {
			if subject.disc.Number == disc {
				requested, found = []discSubject{subject}, true
			}
		}
		if !found {
			return ROMDetailDTO{}, fault.NotFound()
		}
	case len(subjects) == 1:
		requested = subjects
	default:
		for _, subject := range subjects {
			if service.discs.CanCompressFile(ctx, subject.file) {
				requested = append(requested, subject)
			}
		}
		if len(requested) == 0 {
			return ROMDetailDTO{}, fault.Validation("no disc of this title can be compressed")
		}
	}
	if err := service.requestCompressionOf(ctx, requester, *rom, requested); err != nil {
		return ROMDetailDTO{}, err
	}
	service.wakeCompressorIfSet()
	return service.detailFrom(ctx, requester, *rom, subjects)
}

// requestCompressionOf asks for discs of rom to be compressed and records the request. The
// caller wakes the compressor, once however many ROMs it asks for.
func (service *Service) requestCompressionOf(ctx context.Context, requester identity.Requester, rom romdomain.ROM, requested []discSubject) error {
	numbers := make([]int, 0, len(requested))
	for _, subject := range requested {
		if err := service.discs.RequestCompression(ctx, subject.file); err != nil {
			return err
		}
		numbers = append(numbers, subject.disc.Number)
	}
	service.record(ctx, requester, auditdomain.ActionROMCompressRequested, rom.ID, rom.Identity.Title, map[string]any{"discs": numbers})
	return nil
}

func (service *Service) wakeCompressorIfSet() {
	if service.wakeCompressor != nil {
		service.wakeCompressor()
	}
}

// DownloadFilename returns the name an accessible ROM downloads as in format (empty for the
// first of its formats); disc is as for DownloadAs.
func (service *Service) DownloadFilename(ctx context.Context, requester identity.Requester, romID string, format DownloadFormat, disc int) (string, error) {
	rom, subjects, err := service.downloadSubjects(ctx, requester, romID)
	if err != nil {
		return "", err
	}
	chosen, option, err := chooseDownload(subjects, format, disc)
	if err != nil {
		return "", err
	}
	if chosen == nil {
		return downloadTitle(*rom, optionalFilename(primaryDisc(*rom, subjects).disc)) + option.Extension, nil
	}
	return strings.TrimSuffix(chosen.filename, path.Ext(chosen.filename)) + option.Extension, nil
}

func (service *Service) UploadCover(ctx context.Context, requester identity.Requester, romID string, content []byte) (ROMDetailDTO, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.storeCover(ctx, &rom.Identity, content); err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.repository.UpdateROM(ctx, *rom); err != nil {
		return ROMDetailDTO{}, err
	}
	service.record(ctx, requester, auditdomain.ActionROMCoverUploaded, rom.ID, rom.Identity.Title, map[string]any{"size_bytes": len(content)})
	return service.detail(ctx, requester, *rom)
}

// Scrape fills only missing metadata and images. The title and platform are replaced only while
// still inferred from the filename (an unknown platform is always filled in).
//
// The ROM's file is checked against its platform's DAT first (see WithDATCheck); that check is
// kept even when the metadata services then fail or know nothing of the ROM.
func (service *Service) Scrape(ctx context.Context, requester identity.Requester, romID string) (ROMDetailDTO, error) {
	rom, err := service.findAccessibleROM(ctx, requester, romID)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	service.checkCHDs(ctx, *rom)
	if rom, err = service.checkAgainstDAT(ctx, rom); err != nil {
		return ROMDetailDTO{}, err
	}
	if rom == nil {
		return ROMDetailDTO{}, fault.NotFound()
	}
	if service.scraper == nil {
		return ROMDetailDTO{}, fault.Internal(errors.New("scraper is not configured"))
	}
	return service.scrape(ctx, requester, rom)
}

// ScrapeUpload scrapes the ROM an upload created, on behalf of the background job queued once the
// upload is identified. Finding no match, or the ROM having been deleted since, is not an error;
// an unavailable metadata service is, so the job is retried.
func (service *Service) ScrapeUpload(ctx context.Context, uploadID string) error {
	if service.scraper == nil {
		return nil
	}
	romID, err := service.repository.FindROMIDByUploadID(ctx, uploadID)
	if err != nil || romID == nil {
		return err
	}
	rom, err := service.repository.FindROMByID(ctx, *romID)
	if err != nil || rom == nil {
		return err
	}
	// The background job has no requester, so the detail it gets back is unsigned and unused.
	return service.scrapeInBackground(ctx, rom)
}

// ScrapeROM fetches metadata again for a ROM, on behalf of the background job a bulk request
// queued. As for ScrapeUpload, a ROM deleted since or finding no match is not an error.
func (service *Service) ScrapeROM(ctx context.Context, romID string) error {
	if service.scraper == nil {
		return nil
	}
	rom, err := service.repository.FindROMByID(ctx, romID)
	if err != nil || rom == nil {
		return err
	}
	service.checkCHDs(ctx, *rom)
	if rom, err = service.checkAgainstDAT(ctx, rom); err != nil || rom == nil {
		return err
	}
	return service.scrapeInBackground(ctx, rom)
}

// checkCHDs queues the check of each of rom's CHDs that was not checked yet (see WithCHDCheck). It
// is best-effort: the metadata is still worth fetching.
func (service *Service) checkCHDs(ctx context.Context, rom romdomain.ROM) {
	if service.queueCHDCheck == nil {
		return
	}
	subjects, err := service.loadDiscs(ctx, rom)
	if err != nil {
		slog.WarnContext(ctx, "could not look for CHDs to check", "rom_id", rom.ID, "error", err)
		return
	}
	for _, subject := range subjects {
		// A CHD too damaged to be read as a disc is kept as a plain file.
		isCHD := subject.file.Format == romdomain.FormatCHD || subject.file.Format == romdomain.FormatDVD ||
			subject.file.Format == romdomain.FormatFile && strings.EqualFold(path.Ext(subject.filename), ".chd")
		if isCHD && subject.file.CHDCheck == "" {
			service.queueCHDCheck(ctx, subject.file.ID)
		}
	}
}

// checkAgainstDAT checks rom's file against its platform's DAT unless it is already verified, and
// returns the ROM as the check left it (nil if it was deleted meanwhile). A check that fails is
// logged, not returned: the metadata is still worth fetching.
func (service *Service) checkAgainstDAT(ctx context.Context, rom *romdomain.ROM) (*romdomain.ROM, error) {
	if service.datCheck == nil {
		return rom, nil
	}
	if service.verifications != nil {
		checks, err := service.verifications.FileVerifications(ctx, []string{rom.ROMFileID})
		if err != nil {
			return nil, err
		}
		if check, ok := checks[rom.ROMFileID]; ok && check.Status == string(datdomain.StatusVerified) {
			return rom, nil
		}
	}
	if err := service.datCheck(ctx, rom.ROMFileID); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		slog.WarnContext(ctx, "could not check a ROM file against its DAT before fetching metadata", "rom_id", rom.ID, "error", err)
		return rom, nil
	}
	return service.repository.FindROMByID(ctx, rom.ID)
}

// scrapeInBackground scrapes rom for a background job. Finding no match is recorded rather than
// returned, as retrying would find none again.
func (service *Service) scrapeInBackground(ctx context.Context, rom *romdomain.ROM) error {
	_, err := service.scrape(ctx, identity.Requester{}, rom)
	if fault.IsCode(err, fault.CodeNotFound) {
		audit.OrNop(service.events).Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorSystem, Action: auditdomain.ActionROMScrapeNoMatch,
			TargetType: auditdomain.TargetROM, TargetID: rom.ID, TargetName: rom.Identity.Title,
			Details: map[string]any{"platform": rom.Identity.Platform},
		})
		return nil
	}
	return err
}

// scrapeQuery is what the metadata sources are asked about rom: its file's hashes and serial.
func (service *Service) scrapeQuery(ctx context.Context, rom *romdomain.ROM) (ScrapeQuery, error) {
	romFile, err := service.repository.FindROMFileByID(ctx, rom.ROMFileID)
	if err != nil {
		return ScrapeQuery{}, err
	}
	if romFile == nil {
		return ScrapeQuery{}, fault.Internal(fmt.Errorf("rom_file %s not found", rom.ROMFileID))
	}
	query := ScrapeQuery{Platform: rom.Identity.Platform, SHA1: romFile.Hash.SHA1, CRC32: romFile.Hash.CRC32, MD5: romFile.Hash.MD5, Serial: romFile.DiscSerial}
	// Disc databases list track files, so a disc is looked up by its primary track.
	tracks, err := service.repository.FindDiscTracks(ctx, romFile.ID)
	if err != nil {
		return ScrapeQuery{}, err
	}
	if primary, ok := romdomain.PrimaryTrack(tracks); ok {
		query.SHA1, query.CRC32, query.MD5 = primary.Hash.SHA1, primary.Hash.CRC32, primary.Hash.MD5
	}
	return query, nil
}

func (service *Service) scrape(ctx context.Context, requester identity.Requester, rom *romdomain.ROM) (ROMDetailDTO, error) {
	query, err := service.scrapeQuery(ctx, rom)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	result, err := service.scraper.Scrape(ctx, query)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	if result == nil {
		return ROMDetailDTO{}, &fault.Error{Code: fault.CodeNotFound, Message: "no match found for this ROM"}
	}

	identity := &rom.Identity
	inferred := identity.IdentifiedBy == romdomain.IdentifiedByFilename
	if platform := strings.TrimSpace(result.Platform); platform != "" && len(platform) <= MaxPlatformLength &&
		(inferred || romdomain.IsUnknownPlatform(identity.Platform)) {
		identity.Platform = platform
	}
	if title := strings.TrimSpace(result.Title); title != "" && inferred {
		identity.Title = title
		identity.IdentifiedBy = result.Source
		identity.Confidence = scrapedConfidence
	}
	fillMissing(&identity.Region, result.Region)
	fillMissing(&identity.Publisher, result.Publisher)
	fillMissing(&identity.ReleaseYear, result.ReleaseYear)
	if len(strings.TrimSpace(result.Genre)) <= MaxGenreLength {
		fillMissing(&identity.Genre, result.Genre)
	}
	fillMissing(&identity.Description, result.Description)
	if len(identity.Languages) == 0 {
		identity.Languages = result.Languages
	}
	// Links come only from the sources, never from an edit, so the latest are kept.
	if len(result.Links) > 0 {
		identity.Links = result.Links
	}
	if identity.CoverArtPath == nil && len(result.Cover) > 0 {
		if err := service.storeCover(ctx, identity, result.Cover); err != nil {
			return ROMDetailDTO{}, err
		}
	}
	for _, image := range []struct {
		target  **string
		content []byte
	}{
		{&identity.TitleScreenPath, result.TitleScreen},
		{&identity.ScreenshotPath, result.Screenshot},
	} {
		if *image.target != nil || len(image.content) == 0 {
			continue
		}
		storagePath, err := service.storeImage(ctx, image.content)
		if err != nil {
			return ROMDetailDTO{}, err
		}
		*image.target = &storagePath
	}
	if err := service.repository.UpdateROM(ctx, *rom); err != nil {
		return ROMDetailDTO{}, err
	}
	if identity.CoverArtPath == nil && result.CoverFailed != nil {
		// What was found is saved; failing makes a background job try again for the cover.
		return ROMDetailDTO{}, fault.UpstreamUnavailable("the details were saved, but the cover could not be downloaded; try again later", result.CoverFailed)
	}
	return service.detail(ctx, requester, *rom)
}

func fillMissing(target **string, value string) {
	if value = strings.TrimSpace(value); *target == nil && value != "" {
		*target = &value
	}
}

func (service *Service) findAccessibleROM(ctx context.Context, requester identity.Requester, romID string) (*romdomain.ROM, error) {
	rom, err := service.repository.FindROMByID(ctx, romID)
	if err != nil {
		return nil, err
	}
	if rom == nil || !requester.CanAccess(rom.UploaderID) {
		return nil, fault.NotFound()
	}
	return rom, nil
}

func (service *Service) detail(ctx context.Context, requester identity.Requester, rom romdomain.ROM) (ROMDetailDTO, error) {
	subjects, err := service.loadDiscs(ctx, rom)
	if err != nil {
		return ROMDetailDTO{}, err
	}
	return service.detailFrom(ctx, requester, rom, subjects)
}

// detailFrom builds a ROM's detail from discs already loaded by loadDiscs.
func (service *Service) detailFrom(ctx context.Context, requester identity.Requester, rom romdomain.ROM, subjects []discSubject) (ROMDetailDTO, error) {
	primary := primaryDisc(rom, subjects)
	detail := detailOf(rom, primary.file, service.imageSigner(requester))
	detail.Downloads = primary.options
	detail.Disc = service.discDetail(ctx, primary)
	if len(subjects) > 1 {
		detail.Downloads = []DownloadOptionDTO{{Format: DownloadAll, Extension: ".zip"}}
	}
	detail.Discs = make([]DiscEntryDTO, len(subjects))
	for index, subject := range subjects {
		filename := subject.disc.Filename
		if filename == "" {
			filename = subject.filename
		}
		detail.Discs[index] = DiscEntryDTO{
			Number: subject.disc.Number, ROMFileID: subject.file.ID, Filename: filename, Size: subject.file.Size,
			Hash:      hashDTO(subject.file),
			Serial:    subject.file.DiscSerial,
			CHDCheck:  string(subject.file.CHDCheck),
			Disc:      service.discDetail(ctx, subject),
			Downloads: subject.options,
		}
	}
	if err := service.addVerification(ctx, &detail); err != nil {
		return ROMDetailDTO{}, err
	}
	if err := service.addContext(ctx, requester, rom, &detail); err != nil {
		return ROMDetailDTO{}, err
	}
	return detail, nil
}

// addContext names who added the ROM, for anyone else, and the requester's shelves it is on.
func (service *Service) addContext(ctx context.Context, requester identity.Requester, rom romdomain.ROM, detail *ROMDetailDTO) error {
	if service.detailContext == nil || requester.UserID == "" {
		return nil
	}
	if rom.UploaderID != requester.UserID && rom.UploaderID != "" && rom.UploaderID != "system" {
		name, err := service.detailContext.UserDisplayName(ctx, rom.UploaderID)
		if err != nil {
			return err
		}
		if name != "" {
			detail.Uploader = &ROMUploaderDTO{ID: rom.UploaderID, Name: name}
		}
	}
	shelves, err := service.detailContext.ShelvesWithROM(ctx, requester.UserID, rom.ID)
	if err != nil {
		return err
	}
	detail.Shelves = shelves
	return nil
}

// verificationRank orders statuses from worst to best; a disc not yet checked counts as pending.
var verificationRank = map[string]int{"mismatch": 0, "unknown": 1, "unsupported": 2, "no_dat": 3, "pending": 4, "verified": 5}

// addVerification sets each disc's check and the ROM's, which is its worst disc's.
func (service *Service) addVerification(ctx context.Context, detail *ROMDetailDTO) error {
	if service.verifications == nil || len(detail.Discs) == 0 {
		return nil
	}
	ids := make([]string, len(detail.Discs))
	for index, disc := range detail.Discs {
		ids[index] = disc.ROMFileID
	}
	checks, err := service.verifications.FileVerifications(ctx, ids)
	if err != nil || len(checks) == 0 {
		return err
	}
	worst := FileVerification{Status: "pending", Flags: []string{}}
	first := true
	for index, disc := range detail.Discs {
		check, ok := checks[disc.ROMFileID]
		if !ok {
			check = FileVerification{Status: "pending", Flags: []string{}}
		} else {
			detail.Discs[index].Verification = &check
		}
		if first || verificationRank[check.Status] < verificationRank[worst.Status] {
			worst, first = check, false
		}
	}
	detail.Verification = &VerificationDTO{FileVerification: worst}
	if worst.DAT != nil {
		detail.Verification.Tracks = worst.DAT.Tracks
	}
	return nil
}

// discDetail describes a disc image's tracks and compression: a CD or GD-ROM image, a DVD CHD,
// or an ISO image that can become a CHD; nil for other files.
func (service *Service) discDetail(ctx context.Context, subject discSubject) *DiscDTO {
	romFile, tracks := subject.file, subject.tracks
	format := string(romFile.Format)
	canCompress := service.discs != nil && service.discs.CanCompressFile(ctx, romFile)
	switch romFile.Format {
	case romdomain.FormatCHD, romdomain.FormatTracks:
	case romdomain.FormatDVD:
		format = string(romdomain.FormatCHD) // a CHD all the same, holding an ISO
	case romdomain.FormatFile:
		// An ISO image is a disc that can become a CHD; its one track is the ISO itself.
		if !canCompress {
			return nil
		}
		format, tracks = DiscFormatISO, []romdomain.DiscTrack{romdomain.ISOTrack(int64(romFile.Size), romFile.Hash)}
	default:
		return nil
	}
	if len(tracks) == 0 {
		return nil
	}
	disc := &DiscDTO{
		Format: format, Tracks: make([]DiscTrackDTO, len(tracks)),
		CanCompress: canCompress, CompressionRequested: romFile.CompressRequested,
		CompressionFailed: romFile.CompressFailedReason,
		CanRecompress:     service.discs != nil && service.discs.CanRecompressFile(ctx, romFile),
	}
	if romFile.CompressRequested && service.discs != nil {
		if percent, running := service.discs.CompressionProgress(romFile.ID); running {
			disc.CompressionPercent = &percent
		}
	}
	for index, track := range tracks {
		disc.Tracks[index] = DiscTrackDTO{
			Number: track.Number, Mode: track.Mode, Size: track.Size,
			SHA1: track.Hash.SHA1, MD5: track.Hash.MD5, CRC32: track.Hash.CRC32,
		}
	}
	return disc
}

func hashDTO(romFile romdomain.ROMFile) ROMHashDTO {
	return ROMHashDTO{SHA256: romFile.Hash.SHA256, SHA1: romFile.Hash.SHA1, MD5: romFile.Hash.MD5, CRC32: romFile.Hash.CRC32}
}

// detailOf maps a ROM and its content file to the detail response; sign, when set, signs its
// image URLs.
func detailOf(rom romdomain.ROM, romFile romdomain.ROMFile, sign ImageSign) ROMDetailDTO {
	token := signFor(sign, rom.ID)
	return ROMDetailDTO{
		ROMID:          rom.ID,
		Title:          rom.Identity.Title,
		Platform:       rom.Identity.Platform,
		PlatformName:   romdomain.PlatformName(rom.Identity.Platform),
		Region:         rom.Identity.Region,
		Version:        rom.Identity.Version,
		Publisher:      rom.Identity.Publisher,
		ReleaseYear:    rom.Identity.ReleaseYear,
		Genre:          rom.Identity.Genre,
		Description:    rom.Identity.Description,
		Languages:      rom.Identity.Languages,
		Links:          rom.Identity.Links,
		AddedAt:        rom.AddedAt,
		IdentifiedBy:   rom.Identity.IdentifiedBy,
		CoverArtURL:    imageURL(rom.ID, "cover", rom.Identity.CoverArtPath, token),
		TitleScreenURL: imageURL(rom.ID, "media/"+MediaTitleScreen, rom.Identity.TitleScreenPath, token),
		ScreenshotURL:  imageURL(rom.ID, "media/"+MediaScreenshot, rom.Identity.ScreenshotPath, token),
		Hash:           hashDTO(romFile),
	}
}

// optionalUnlessWhitespace stores a trimmed copy of value, or nil when it is blank.
func optionalUnlessWhitespace(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// normalizePlatform stores catalog platforms by their lowercase key and keeps other names as
// entered, so a platform named by a metadata source keeps its capitalization.
func normalizePlatform(raw string) string {
	trimmed := strings.TrimSpace(raw)
	key := romdomain.PlatformKeyForName(trimmed)
	if _, known := romdomain.PlatformByKey(key); known {
		return key
	}
	return trimmed
}

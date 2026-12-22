package dat

import (
	"context"
	"errors"
	"io"
	"strconv"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/utf8cut"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
	"github.com/lcmps/retroxide/domain/identity"
	romdomain "github.com/lcmps/retroxide/domain/rom"
)

// FileDTO is a DAT as administrators see it.
type FileDTO struct {
	ID           int64      `json:"id"`
	Platform     string     `json:"platform"`
	PlatformName string     `json:"platform_name"`
	Source       string     `json:"source" ts:"DatSource"`
	Kind         string     `json:"kind" ts:"DatKind"`
	Name         string     `json:"name"`
	Version      string     `json:"version"`
	State        string     `json:"state" ts:"DatState"`
	Error        string     `json:"error,omitempty"`
	Games        int        `json:"games"`
	Entries      int        `json:"entries"`
	Tracks       string     `json:"tracks" ts:"DatTracks"`
	ImportedAt   *time.Time `json:"imported_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// MissingPlatform is a platform in use without a DAT.
type MissingPlatform struct {
	Platform     string `json:"platform"`
	PlatformName string `json:"platform_name"`
	// Libretro says whether libretro keeps a DAT for it, to be downloaded.
	Libretro bool `json:"libretro"`
}

// Listing is every DAT, with the platforms in use that have none.
type Listing struct {
	Items   []FileDTO         `json:"items"`
	Missing []MissingPlatform `json:"missing"`
	// Download says whether DATs are downloaded from libretro.
	Download bool `json:"download"`
}

// AdminAPI lets administrators manage DATs.
type AdminAPI interface {
	List(ctx context.Context, requester identity.Requester) (Listing, error)
	Upload(ctx context.Context, requester identity.Requester, content io.Reader, platform string) (FileDTO, error)
	Delete(ctx context.Context, requester identity.Requester, id int64) error
	Refresh(ctx context.Context, requester identity.Requester) error
}

// Admin lets administrators list, upload, delete and refresh DATs.
type Admin struct {
	repository Repository
	files      DATFiles
	importer   *Importer
	events     audit.Recorder
}

var _ AdminAPI = (*Admin)(nil)

func NewAdmin(repository Repository, files DATFiles, importer *Importer) *Admin {
	return &Admin{repository: repository, files: files, importer: importer}
}

func (admin *Admin) WithAudit(recorder audit.Recorder) *Admin {
	admin.events = recorder
	return admin
}

func toDTO(file File) FileDTO {
	return FileDTO{
		ID: file.ID, Platform: file.Platform, PlatformName: romdomain.PlatformName(file.Platform),
		Source: string(file.Source), Kind: string(file.Kind), Name: file.Name, Version: file.Version,
		State: string(file.State), Error: file.Error, Games: file.Games, Entries: file.Entries,
		Tracks: string(file.Tracks), ImportedAt: file.ImportedAt, UpdatedAt: file.UpdatedAt,
	}
}

func (admin *Admin) List(ctx context.Context, requester identity.Requester) (Listing, error) {
	if !requester.IsAdmin() {
		return Listing{}, fault.Forbidden()
	}
	files, err := admin.repository.ListDATFiles(ctx)
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Items: make([]FileDTO, 0, len(files)), Missing: []MissingPlatform{}, Download: admin.importer.Downloads()}
	covered := map[string]bool{}
	for _, file := range files {
		listing.Items = append(listing.Items, toDTO(file))
		if file.State == datdomain.StateActive {
			covered[file.Platform] = true
		}
	}
	platforms, err := admin.repository.PlatformsInUse(ctx)
	if err != nil {
		return Listing{}, err
	}
	for _, platform := range platforms {
		if covered[platform] || platform == "" || platform == romdomain.PlatformUnknown {
			continue
		}
		listing.Missing = append(listing.Missing, MissingPlatform{
			Platform: platform, PlatformName: romdomain.PlatformName(platform),
			Libretro: admin.importer.remote != nil && admin.importer.remote.Has(platform),
		})
	}
	return listing, nil
}

// Upload keeps an uploaded DAT to be imported as platform's, replacing the libretro one. The
// platform is told from the DAT's name when not given. Only the start of the DAT is read here;
// the import that follows reads the rest, and a DAT failing there leaves the active one in place.
func (admin *Admin) Upload(ctx context.Context, requester identity.Requester, content io.Reader, platform string) (FileDTO, error) {
	if !requester.IsAdmin() {
		return FileDTO{}, fault.Forbidden()
	}
	if platform != "" {
		known, ok := romdomain.PlatformByKey(platform)
		if !ok {
			return FileDTO{}, fault.Validation("unknown platform " + strconv.Quote(platform))
		}
		platform = known.Key
	}
	temporary, err := admin.files.Save(content)
	if err != nil {
		return FileDTO{}, err
	}
	kept := false
	defer func() {
		if !kept {
			admin.files.Discard(temporary)
		}
	}()
	header, err := admin.files.Read(ctx, temporary, func(datdomain.Game, []datdomain.Entry) error { return errEnough })
	if err != nil && !errors.Is(err, errEnough) {
		return FileDTO{}, fault.Validation("the file is not a DAT that can be read: " + utf8cut.Bytes(err.Error(), maxEventReason))
	}
	if platform == "" {
		if platform = admin.files.GuessPlatform(header.Name); platform == "" {
			return FileDTO{}, fault.PlatformRequired("choose the platform this DAT is for")
		}
	}
	digest, err := admin.files.Digest(temporary)
	if err != nil {
		return FileDTO{}, err
	}
	kind := datdomain.KindOf(header)
	file, err := admin.repository.CreateDATFile(ctx, File{
		Platform: platform, Source: datdomain.SourceUpload, Kind: kind,
		Name: utf8cut.Bytes(firstNonEmpty(header.Name, header.Description, platform), maxNameLength), Version: utf8cut.Bytes(header.Version, maxNameLength),
		SHA256: digest, Tracks: tracksFor(datdomain.SourceUpload, kind), CreatedBy: requester.UserID,
	})
	if err != nil {
		return FileDTO{}, err
	}
	if _, err := admin.files.Keep(temporary, file.ID); err != nil {
		_ = admin.repository.FailDATFile(ctx, file.ID, utf8cut.Bytes(err.Error(), maxFailureReason))
		return FileDTO{}, err
	}
	kept = true
	admin.importer.Wake()
	return toDTO(file), nil
}

// Delete removes an uploaded DAT; its platform goes back to libretro's, when there is one.
// libretro's own DATs cannot be deleted, only replaced by an upload.
func (admin *Admin) Delete(ctx context.Context, requester identity.Requester, id int64) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	file, err := admin.repository.FindDATFile(ctx, id)
	if err != nil {
		return err
	}
	if file == nil || file.State == datdomain.StateRetired {
		return fault.NotFound()
	}
	if file.Source == datdomain.SourceLibretro && file.State != datdomain.StateFailed {
		return fault.ConflictBecause("libretro's DATs are replaced by uploading a DAT, not deleted")
	}
	if err := admin.repository.DeleteDATFile(ctx, id); err != nil {
		return err
	}
	admin.files.Discard(admin.files.Path(id))
	if admin.events != nil {
		admin.events.Record(ctx, auditdomain.Event{
			ActorKind: auditdomain.ActorUser, ActorID: requester.UserID, Action: auditdomain.ActionDATDeleted,
			TargetType: auditdomain.TargetDAT, TargetID: strconv.FormatInt(id, 10), TargetName: file.Name,
			Details: map[string]any{"platform": file.Platform, "source": string(file.Source)},
		})
	}
	if file.State == datdomain.StateActive {
		admin.importer.request(file.Platform, refreshRequest{reverify: true})
	} else {
		admin.importer.Wake()
	}
	return nil
}

// Refresh checks libretro for newer DATs now, in the background.
func (admin *Admin) Refresh(ctx context.Context, requester identity.Requester) error {
	if !requester.IsAdmin() {
		return fault.Forbidden()
	}
	return admin.importer.RefreshAll(ctx, true)
}

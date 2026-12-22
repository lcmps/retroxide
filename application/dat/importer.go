package dat

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"unicode/utf8"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/live"
	auditdomain "github.com/lcmps/retroxide/domain/audit"
	datdomain "github.com/lcmps/retroxide/domain/dat"
)

// importBatchRows is how many games and files are stored per transaction.
const importBatchRows = 5000

// deleteBatch is how many games of retired DATs are deleted at a time.
const deleteBatch = 1000

// maxFailureReason bounds the reason a failed DAT keeps, and maxEventReason the one its event
// carries, in bytes.
const (
	maxFailureReason = 1000
	maxEventReason   = 300
	maxNameLength    = 255
)

// Remote is where platforms' DATs are downloaded from: libretro's database.
type Remote interface {
	// Has reports whether the remote keeps a DAT for platform.
	Has(platform string) bool
	Kind(platform string) datdomain.Kind
	// Fetch returns the path of platform's DAT, downloaded or cached, or "" when there is none.
	// With revalidate a cached copy is checked with the server.
	Fetch(ctx context.Context, platform string, revalidate bool) (string, error)
}

// DATFiles reads DAT files and keeps uploaded ones until they are imported.
type DATFiles interface {
	Read(ctx context.Context, path string, visit func(datdomain.Game, []datdomain.Entry) error) (datdomain.Header, error)
	Digest(path string) (string, error)
	// Save writes an upload to a temporary file, refusing one too large.
	Save(reader io.Reader) (string, error)
	// Keep files a saved upload under its DAT's ID, where Path finds it.
	Keep(temporary string, id int64) (string, error)
	Path(id int64) string
	Discard(path string)
	// GuessPlatform names the platform a DAT's header name is for, or "".
	GuessPlatform(name string) string
}

// PlatformVerifier checks every file of a platform.
type PlatformVerifier interface {
	VerifyPlatform(ctx context.Context, platform string) (int, error)
}

type refreshRequest struct {
	// revalidate asks the remote whether a cached DAT changed; reverify checks the platform's
	// files even when no DAT is imported, as after one is deleted.
	revalidate, reverify bool
}

// Importer imports DATs one at a time in the background: uploads waiting to be imported, and
// libretro's DATs for the platforms the library holds.
type Importer struct {
	repository Repository
	files      DATFiles
	// remote is nil when downloading DATs is turned off.
	remote   Remote
	verifier PlatformVerifier
	events   audit.Recorder
	logger   *slog.Logger
	wake     chan struct{}
	// publisher tells open pages when a DAT starts or finishes importing.
	publisher live.Publisher

	mu       sync.Mutex
	requests map[string]refreshRequest
	// asked remembers the platforms a missing DAT was asked for since the start.
	asked map[string]bool
}

func NewImporter(repository Repository, files DATFiles, remote Remote, verifier PlatformVerifier, logger *slog.Logger) *Importer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Importer{
		repository: repository, files: files, remote: remote, verifier: verifier, logger: logger,
		wake: make(chan struct{}, 1), requests: map[string]refreshRequest{}, asked: map[string]bool{},
	}
}

// WithAudit records DATs imported and failing to import.
func (importer *Importer) WithAudit(recorder audit.Recorder) *Importer {
	importer.events = recorder
	return importer
}

// WithLive tells publisher when a DAT starts or finishes importing.
func (importer *Importer) WithLive(publisher live.Publisher) *Importer {
	importer.publisher = publisher
	return importer
}

func (importer *Importer) announce() {
	if importer.publisher != nil {
		importer.publisher.Publish(live.TopicDATs)
	}
}

// Downloads reports whether DATs are downloaded from libretro.
func (importer *Importer) Downloads() bool { return importer.remote != nil }

// Wake makes the importer look for work now.
func (importer *Importer) Wake() {
	select {
	case importer.wake <- struct{}{}:
	default:
	}
}

// Missing asks for the DAT of a platform found to have none, once per start.
func (importer *Importer) Missing(_ context.Context, platform string) {
	if importer.remote == nil || !importer.remote.Has(platform) {
		return
	}
	importer.mu.Lock()
	if importer.asked[platform] {
		importer.mu.Unlock()
		return
	}
	importer.asked[platform] = true
	importer.mu.Unlock()
	importer.request(platform, refreshRequest{})
}

func (importer *Importer) request(platform string, request refreshRequest) {
	importer.mu.Lock()
	current := importer.requests[platform]
	importer.requests[platform] = refreshRequest{
		revalidate: current.revalidate || request.revalidate, reverify: current.reverify || request.reverify,
	}
	importer.mu.Unlock()
	importer.Wake()
}

// RefreshAll looks for a newer libretro DAT for every platform in use without an uploaded one.
// Without revalidate, a cached DAT is only checked with libretro once it is a week old.
func (importer *Importer) RefreshAll(ctx context.Context, revalidate bool) error {
	if importer.remote == nil {
		return nil
	}
	platforms, err := importer.repository.PlatformsInUse(ctx)
	if err != nil {
		return err
	}
	for _, platform := range platforms {
		if importer.remote.Has(platform) {
			importer.request(platform, refreshRequest{revalidate: revalidate})
		}
	}
	return nil
}

// Run imports DATs until ctx ends. It first fails imports a stopped server left half done, and
// asks for the DATs of the platforms in use that have none.
func (importer *Importer) Run(ctx context.Context) {
	if _, err := importer.repository.CleanHalfImports(ctx); err != nil {
		importer.logger.WarnContext(ctx, "could not clean up interrupted DAT imports", "error", err)
	}
	if files, err := importer.repository.ListDATFiles(ctx); err == nil {
		for _, file := range files {
			if file.Source == datdomain.SourceUpload && file.State == datdomain.StateFailed {
				importer.files.Discard(importer.files.Path(file.ID))
			}
		}
	}
	if platforms, err := importer.repository.PlatformsInUse(ctx); err == nil {
		for _, platform := range platforms {
			if active, err := importer.repository.ActiveDAT(ctx, platform); err == nil && active == nil {
				importer.Missing(ctx, platform)
			}
		}
	}
	for {
		importer.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-importer.wake:
		}
	}
}

// RunOnce imports the uploads waiting, then the DATs asked for, then deletes the rows of
// replaced DATs.
func (importer *Importer) RunOnce(ctx context.Context) {
	for ctx.Err() == nil {
		file, err := importer.repository.NextPendingDAT(ctx)
		if err != nil {
			importer.logger.WarnContext(ctx, "could not find DATs to import", "error", err)
			break
		}
		if file == nil {
			break
		}
		path := importer.files.Path(file.ID)
		_ = importer.importFile(ctx, *file, path)
		if ctx.Err() == nil {
			importer.files.Discard(path)
		}
	}

	importer.mu.Lock()
	requests := importer.requests
	importer.requests = map[string]refreshRequest{}
	importer.mu.Unlock()
	platforms := make([]string, 0, len(requests))
	for platform := range requests {
		platforms = append(platforms, platform)
	}
	slices.Sort(platforms)
	for _, platform := range platforms {
		if ctx.Err() != nil {
			return
		}
		importer.refresh(ctx, platform, requests[platform])
	}

	for ctx.Err() == nil {
		deleted, err := importer.repository.DeleteRetiredDATRows(ctx, deleteBatch)
		if err != nil {
			importer.logger.WarnContext(ctx, "could not delete replaced DATs", "error", err)
			return
		}
		if deleted == 0 {
			return
		}
	}
}

// refresh imports platform's libretro DAT when it changed, unless an uploaded DAT replaces it.
func (importer *Importer) refresh(ctx context.Context, platform string, request refreshRequest) {
	imported := false
	active, err := importer.repository.ActiveDAT(ctx, platform)
	if err != nil {
		importer.logger.WarnContext(ctx, "could not read a platform's DAT", "platform", platform, "error", err)
		return
	}
	if importer.remote != nil && importer.remote.Has(platform) && (active == nil || active.Source == datdomain.SourceLibretro) {
		imported = importer.fetch(ctx, platform, active, request.revalidate)
	}
	if request.reverify && !imported && ctx.Err() == nil {
		if _, err := importer.verifier.VerifyPlatform(ctx, platform); err != nil && ctx.Err() == nil {
			importer.logger.WarnContext(ctx, "could not check a platform's files", "platform", platform, "error", err)
		}
	}
}

func (importer *Importer) fetch(ctx context.Context, platform string, active *File, revalidate bool) bool {
	path, err := importer.remote.Fetch(ctx, platform, revalidate)
	if err != nil {
		importer.logger.WarnContext(ctx, "could not download a DAT", "platform", platform, "error", err)
		return false
	}
	if path == "" {
		return false
	}
	digest, err := importer.files.Digest(path)
	if err != nil {
		importer.logger.WarnContext(ctx, "could not read a downloaded DAT", "platform", platform, "error", err)
		return false
	}
	if active != nil && active.SHA256 == digest && active.Reader >= ReaderVersion {
		if err := importer.repository.TouchDATFile(ctx, active.ID); err != nil {
			importer.logger.WarnContext(ctx, "could not note a DAT is current", "platform", platform, "error", err)
		}
		return false
	}
	kind := importer.remote.Kind(platform)
	file, err := importer.repository.CreateDATFile(ctx, File{
		Platform: platform, Source: datdomain.SourceLibretro, Kind: kind, Name: platform, SHA256: digest, Tracks: tracksFor(datdomain.SourceLibretro, kind), Reader: ReaderVersion,
	})
	if err != nil {
		importer.logger.WarnContext(ctx, "could not start a DAT import", "platform", platform, "error", err)
		return false
	}
	return importer.importFile(ctx, file, path) == nil
}

// tracksFor says which tracks of a disc a DAT lists: libretro's Redump DATs hold only the first.
func tracksFor(source datdomain.Source, kind datdomain.Kind) datdomain.Tracks {
	if source == datdomain.SourceLibretro && kind == datdomain.KindRedump {
		return datdomain.TracksFirst
	}
	return datdomain.TracksAll
}

// importFile stores the DAT at path as file's games, a batch at a time, then makes it its
// platform's active DAT and checks the platform's files against it. A DAT that cannot be read
// is marked failed and the active one stays.
func (importer *Importer) importFile(ctx context.Context, file File, path string) error {
	err := importer.load(ctx, &file, path)
	if err == nil {
		err = importer.repository.ActivateDATFile(ctx, file)
	}
	// Imported or failed, the DAT's page can show it now, before its platform is checked.
	importer.announce()
	if err != nil {
		if ctx.Err() != nil {
			// The server is stopping: the next start marks the import failed.
			return err
		}
		reason := cut(err.Error(), maxFailureReason)
		if failErr := importer.repository.FailDATFile(ctx, file.ID, reason); failErr != nil {
			importer.logger.WarnContext(ctx, "could not mark a DAT failed", "dat_file_id", file.ID, "error", failErr)
		}
		importer.logger.WarnContext(ctx, "could not import a DAT", "platform", file.Platform, "source", file.Source, "error", err)
		importer.record(ctx, file, auditdomain.ActionDATImportFailed, map[string]any{
			"platform": file.Platform, "source": string(file.Source), "reason": cut(err.Error(), maxEventReason),
		})
		return err
	}
	importer.logger.InfoContext(ctx, "imported a DAT", "platform", file.Platform, "source", file.Source, "name", file.Name, "games", file.Games)
	importer.record(ctx, file, auditdomain.ActionDATImported, map[string]any{
		"platform": file.Platform, "source": string(file.Source), "name": file.Name, "version": file.Version,
		"games": file.Games, "entries": file.Entries,
	})
	if _, err := importer.verifier.VerifyPlatform(ctx, file.Platform); err != nil && ctx.Err() == nil {
		importer.logger.WarnContext(ctx, "could not check a platform's files", "platform", file.Platform, "error", err)
	}
	return nil
}

// load reads the DAT into file's rows and sets its name, version, kind and counts.
func (importer *Importer) load(ctx context.Context, file *File, path string) error {
	if err := importer.repository.StartDATImport(ctx, file.ID); err != nil {
		return err
	}
	importer.announce()
	stored := map[string]int64{}
	var batch []ImportGame
	inBatch := map[string]int{}
	rows := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := importer.repository.AppendDATGames(ctx, file.ID, batch); err != nil {
			return err
		}
		for _, game := range batch {
			stored[game.Game.Name] = game.ID
		}
		batch, rows = batch[:0], 0
		clear(inBatch)
		return nil
	}
	file.Games, file.Entries = 0, 0
	header, err := importer.files.Read(ctx, path, func(game datdomain.Game, entries []datdomain.Entry) error {
		file.Entries += len(entries)
		rows += len(entries) + 1
		// A game listed again further on gets its files added to the one stored.
		if index, ok := inBatch[game.Name]; ok {
			batch[index].Entries = append(batch[index].Entries, entries...)
			batch[index].Game.Serials = append(batch[index].Game.Serials, game.Serials...)
		} else {
			id := stored[game.Name]
			if id == 0 {
				file.Games++
			}
			inBatch[game.Name] = len(batch)
			batch = append(batch, ImportGame{ID: id, Game: game, Entries: entries})
		}
		if rows >= importBatchRows {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}
	file.Name = cut(firstNonEmpty(header.Name, header.Description, file.Name), maxNameLength)
	file.Version = cut(header.Version, maxNameLength)
	if file.Source == datdomain.SourceUpload {
		file.Kind = datdomain.KindOf(header)
	}
	file.Tracks = tracksFor(file.Source, file.Kind)
	return nil
}

func (importer *Importer) record(ctx context.Context, file File, action string, details map[string]any) {
	if importer.events == nil {
		return
	}
	importer.events.Record(ctx, auditdomain.Event{
		ActorKind: auditdomain.ActorSystem, Action: action, TargetType: auditdomain.TargetDAT,
		TargetID: strconv.FormatInt(file.ID, 10), TargetName: file.Name, Details: details,
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// cut shortens text to limit bytes without splitting a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}

var errEnough = errors.New("enough of the DAT was read")

package factory

import (
	"context"
	appdat "github.com/lcmps/retroxide/application/dat"
	"github.com/lcmps/retroxide/application/discs"
	"github.com/lcmps/retroxide/application/live"
	"github.com/lcmps/retroxide/application/notifications"
	appstorage "github.com/lcmps/retroxide/application/storage"
	"github.com/lcmps/retroxide/infrastructure/crypto"
	infradat "github.com/lcmps/retroxide/infrastructure/dat"
	"github.com/lcmps/retroxide/infrastructure/discimage"
	"github.com/lcmps/retroxide/infrastructure/imaging"
	"github.com/lcmps/retroxide/infrastructure/metrics"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"github.com/lcmps/retroxide/application/audit"
	"github.com/lcmps/retroxide/application/auth"
	"github.com/lcmps/retroxide/application/bios"
	"github.com/lcmps/retroxide/application/jobs"
	"github.com/lcmps/retroxide/application/libraries"
	"github.com/lcmps/retroxide/application/rom"
	"github.com/lcmps/retroxide/application/share"
	"github.com/lcmps/retroxide/application/uploads"
	"github.com/lcmps/retroxide/application/users"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	infraauth "github.com/lcmps/retroxide/infrastructure/auth"
	"github.com/lcmps/retroxide/infrastructure/biosdat"
	"github.com/lcmps/retroxide/infrastructure/config"
	hashadapter "github.com/lcmps/retroxide/infrastructure/hash"
	"github.com/lcmps/retroxide/infrastructure/observability"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"github.com/lcmps/retroxide/infrastructure/scraper"
	"github.com/lcmps/retroxide/infrastructure/storage"
)

const scraperTimeout = 30 * time.Second

// authenticatedUserCacheTTL bounds how long a user's role and token version are kept between
// requests; changes made in this process clear the entry sooner.
const authenticatedUserCacheTTL = 10 * time.Second

// datCacheMaxAge is how long downloaded libretro databases are used before being revalidated.
const datCacheMaxAge = 7 * 24 * time.Hour

// NewScraper returns the metadata scraper, keeping libretro's databases in the storage folder
// (a hidden folder the storage layout ignores) between restarts.
func NewScraper(settings config.Config) *scraper.Client {
	return scraper.NewClient(&http.Client{Timeout: scraperTimeout}, scraper.DefaultEndpoints()).
		CacheDatabasesIn(filepath.Join(settings.StorageRoot, ".cache", "libretro"), datCacheMaxAge)
}

type Services struct {
	Uploads       *uploads.UploadService
	ROMs          *rom.Service
	Bulk          *rom.BulkService
	Libraries     *libraries.Service
	Sessions      *auth.SessionService
	Clients       *auth.ClientService
	Authenticator *auth.Authenticator
	Users         *users.Service
	Identifier    *persistence.Identifier
	// Metrics counts the server's activity for monitoring.
	Metrics *metrics.Registry
	// Discs indexes, assembles, compresses, and archives disc images.
	Discs *discs.Service
	// DiscsUploaded is signalled when a disc is stored as tracks, to start compressing it.
	DiscsUploaded chan struct{}
	// BIOS serves BIOS files, and BIOSList recognizes them; both are nil when the bundled list
	// cannot be read, which leaves BIOS support off.
	BIOS     *bios.Service
	BIOSList *biosdat.Catalog
	// Share makes and redeems single-use links that copy a ROM into another library.
	Share *share.Service
	// Audit records audited actions; AuditLog reads them back for administrators.
	Audit audit.Recorder
	// Dispatcher queues webhook deliveries of the events endpoints subscribe to.
	Dispatcher *notifications.Dispatcher
	// WebhookSender sends the deliveries the dispatcher queues; Sealer keeps their secrets.
	WebhookSender *notifications.Sender
	// Webhooks lets administrators manage webhook endpoints.
	Webhooks *notifications.Admin
	Sealer   *crypto.Sealer
	// JobSubjects names what a failed job was about, for its event.
	JobSubjects jobs.JobSubjects
	AuditLog    *audit.Service
	// Jobs shows administrators the background work, and retries, cancels and clears it.
	Jobs *jobs.Admin
	// ImageLinks signs the image URLs in API responses and verifies them when images are served.
	ImageLinks *infraauth.ImageLinkSigner
	// Storage keeps stored files across the storage volumes; Drainer moves files off volumes
	// being drained; StorageUsage measures what they hold.
	Storage      *storage.Pool
	Drainer      *storage.Drainer
	StorageUsage *appstorage.Usage
	// StorageAdmin lets administrators see the storage and manage its volumes.
	StorageAdmin *appstorage.Admin
	// Verifier checks ROM files against their platform's DAT of known good dumps; DATImporter
	// imports those DATs, and DATAdmin lets administrators manage them.
	Verifier    *appdat.Verifier
	DATImporter *appdat.Importer
	DATAdmin    *appdat.Admin
	// DATCollection tells how much of each DAT the library holds.
	DATCollection *appdat.Collection
	// Live tells open pages that something they show has changed.
	Live *live.Hub
}

// imageLinkWindow is how long the signed image URLs in API responses stay the same (and so
// cacheable by the browser); a URL stays valid for one window after the one it was signed in.
const imageLinkWindow = 24 * time.Hour

func NewServices(settings config.Config, repositories *persistence.Repositories, queue *jobs.AnnouncingQueue, hub *live.Hub, pool *storage.Pool, hasher auth.PasswordHasher, tokens auth.TokenService, logger *slog.Logger) *Services {
	registry := metrics.NewRegistry(func(ctx context.Context) (metrics.Counts, error) {
		counts, err := repositories.CountForMetrics(ctx)
		return metrics.Counts(counts), err
	}, pool.FreeSpace)
	// Every audited action goes through one recorder, which completes the event and keeps it.
	dispatcher := notifications.NewDispatcher(repositories, repositories, logger)
	// Webhook addresses and tokens are sealed with a key derived from the JWT secret, which is
	// always at least 32 characters, so the sealer cannot fail to be made.
	sealer, err := crypto.NewSealer(settings.JWTSecret)
	if err != nil {
		panic(err)
	}
	sender := notifications.NewSender(repositories, repositories, sealer, notifications.Formatter{PublicURL: settings.PublicURL}, logger).
		OnAttempt(registry.CountWebhookDelivery)
	dispatcher.OnQueued(sender.Wake)
	recorder := audit.Fanout(logger, repositories, audit.NewStoreRecorder(repositories, logger), dispatcher)
	uploadAudit := metrics.NewCountingAudit(observability.NewAuditLogger(logger).WithRecorder(recorder), registry)
	// Authenticated requests read the user's role and token version from a short cache; the
	// services that change users clear it, so a logout or role change still applies at once.
	authenticator := auth.NewAuthenticator(tokens, repositories, repositories).WithUserCache(authenticatedUserCacheTTL)
	sessions := auth.NewSessionService(repositories, hasher, tokens, repositories).WithUserChangeListener(authenticator).WithAudit(recorder).WithVersion(settings.Version)
	scraperClient := NewScraper(settings)
	datFiles := infradat.NewFiles(filepath.Join(settings.StorageRoot, ".cache", "dat-uploads"))
	verifier := appdat.NewVerifier(repositories, pool, logger).WithAudit(recorder)
	var remote appdat.Remote
	if settings.DATDownload {
		remote = infradat.NewLibretro(scraperClient)
	}
	importer := appdat.NewImporter(repositories, datFiles, remote, verifier, logger).WithAudit(recorder).WithLive(hub)
	verifier.OnMissingDAT(importer.Missing)
	queueFileCheck := func(ctx context.Context, romFileID string) {
		if err := queue.Enqueue(ctx, jobsdomain.Payload{Kind: jobsdomain.KindVerifyROM, ROMFileID: romFileID}); err != nil {
			logger.WarnContext(ctx, "could not queue a file's check", "rom_file_id", romFileID, "error", err)
		}
	}
	queueCHDRepair := func(ctx context.Context, romFileID string) error {
		return queue.Enqueue(ctx, jobsdomain.Payload{Kind: jobsdomain.KindRepairCHD, ROMFileID: romFileID})
	}
	discService := discs.NewService(repositories, pool, hashadapter.New(), discimage.NewImages(hashadapter.New()), discimage.NewCompressor()).WithAudit(recorder, repositories).WithLive(hub).
		OnDiscChanged(queueFileCheck)
	verifier.WithSerials(discService)
	discsUploaded := make(chan struct{}, 1)
	wakeCompressor := func() {
		select {
		case discsUploaded <- struct{}{}:
		default: // a wake-up is already pending
		}
	}
	biosList, err := biosdat.NewCatalog(filepath.Join(settings.StorageRoot, ".cache", "bios"), biosdat.DefaultSource, &http.Client{Timeout: scraperTimeout})
	if err != nil {
		logger.Error("BIOS support is off: the bundled list of known BIOS files cannot be read", "error", err)
	}
	imageLinks := infraauth.NewImageLinkSigner(settings.JWTSecret, imageLinkWindow)
	services := &Services{
		Audit:         recorder,
		JobSubjects:   repositories,
		Dispatcher:    dispatcher,
		WebhookSender: sender,
		Webhooks:      notifications.NewAdmin(repositories, sealer, sender, dispatcher).WithAudit(recorder),
		Sealer:        sealer,
		AuditLog:      audit.NewService(repositories),
		Jobs:          jobs.NewAdmin(repositories, discService, func() { wakeCompressor(); queue.Notify() }).WithAudit(recorder).WithLive(hub),
		ImageLinks:    imageLinks,
		Storage:       pool,
		Drainer:       storage.NewDrainer(pool, appstorage.RecordDrainFinished(recorder)).OnChange(func() { hub.Publish(live.TopicStorage) }),
		Discs:         discService,
		DiscsUploaded: discsUploaded,
		Uploads: uploads.NewUploadService(
			repositories, repositories, pool, hashadapter.New(), queue, uploadAudit,
			uploads.UploadPolicy{
				MaxUploadBytes:    settings.MaxUploadBytes,
				AllowedMIMETypes:  settings.AllowedUploadMIMETypes,
				AllowedExtensions: settings.AllowedUploadExtensions,
			},
		).WithSessions(repositories, pool, hashadapter.New()).WithDiscAssembly(discService, wakeCompressor, settings.CompressDiscs),
		ROMs:          rom.NewService(repositories, pool, uploadAudit, metrics.NewCountingScraper(scraperClient, registry)).WithThumbnails(imaging.NewThumbnailer()).WithDiscs(discService, wakeCompressor).WithImageLinks(imageLinks).WithAudit(recorder).WithVerifications(repositories).WithDATCheck(verifier.Verify).WithCHDCheck(queueFileCheck).WithCHDRepair(queueCHDRepair).WithDetailContext(repositories),
		Libraries:     libraries.NewService(repositories, repositories),
		Sessions:      sessions,
		Metrics:       registry,
		Users:         users.NewService(repositories, hasher, sessions).WithUserChangeListener(authenticator).WithAudit(recorder),
		Clients:       auth.NewClientService(repositories).WithAudit(recorder),
		Authenticator: authenticator,
		Identifier:    persistence.NewIdentifier(repositories.DB).WithDiscs(discService).WithAudit(recorder),
		Share:         share.NewService(repositories, pool).WithAudit(recorder),
	}
	if biosList != nil {
		services.BIOSList = biosList
		services.BIOS = bios.NewService(repositories, pool, biosList).WithAudit(recorder)
		services.Uploads.WithBIOS(biosList, repositories)
		services.Identifier.WithBIOS(biosList)
	}
	services.StorageUsage = appstorage.NewUsage(pool, repositories, services.Drainer, logger)
	registry.WithStorage(func() []metrics.StorageVolume {
		measured := services.StorageUsage.Measured()
		volumes := make([]metrics.StorageVolume, len(measured))
		for index, volume := range measured {
			volumes[index] = metrics.StorageVolume{
				ID: volume.ID, Online: volume.Online, Measured: volume.Measured, Counted: volume.MeasuredAt != nil,
				Total: volume.Total, Free: volume.Free, ROM: volume.ROM, Image: volume.Image, Other: volume.Other,
			}
		}
		return volumes
	})
	services.Live = hub
	services.Verifier = verifier
	services.DATImporter = importer
	services.DATAdmin = appdat.NewAdmin(repositories, datFiles, importer).WithAudit(recorder)
	services.DATCollection = appdat.NewCollection(repositories, repositories)
	services.StorageAdmin = appstorage.NewAdmin(repositories, pool, services.StorageUsage, services.Drainer).WithAudit(recorder).WithDuplicates(services.Discs)
	if settings.DBDriver == "sqlite" {
		// No volume may hold, or be held in, the database's folder.
		services.StorageAdmin.Protecting(filepath.Dir(settings.SQLitePath))
	}
	services.Bulk = rom.NewBulkService(services.ROMs, repositories).WithLibraries(services.Libraries).WithRescrapes(repositories, queue.Notify)
	return services
}

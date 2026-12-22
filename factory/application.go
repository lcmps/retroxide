package factory

import (
	"context"
	"errors"
	"fmt"
	appstorage "github.com/lcmps/retroxide/application/storage"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"

	authfeature "github.com/lcmps/retroxide/application/auth"
	"github.com/lcmps/retroxide/application/fault"
	"github.com/lcmps/retroxide/application/id"
	"github.com/lcmps/retroxide/application/jobs"
	"github.com/lcmps/retroxide/application/live"
	authdomain "github.com/lcmps/retroxide/domain/auth"
	"github.com/lcmps/retroxide/domain/identity"
	jobsdomain "github.com/lcmps/retroxide/domain/jobs"
	"github.com/lcmps/retroxide/infrastructure/auth"
	"github.com/lcmps/retroxide/infrastructure/config"
	"github.com/lcmps/retroxide/infrastructure/persistence"
	"gorm.io/gorm"
)

type Application struct {
	Config   config.Config
	Database *gorm.DB
	Router   http.Handler
	Logger   *slog.Logger
	JobQueue jobs.Queue
	// Live ends the open event streams when the server stops, so it need not wait for them.
	Live *live.Hub
	// JobPools are the background workers that process JobQueue.
	JobPools   []jobs.Pool
	Identifier jobs.Identifier
	// Maintenance runs periodic chores, such as removing unreferenced files, until its context
	// ends.
	Maintenance func(context.Context)
}

func NewApplication(ctx context.Context, settings config.Config, logger *slog.Logger) (*Application, error) {
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	repositories, database, err := NewRepositories(ctx, settings)
	if err != nil {
		return nil, err
	}
	return assembleApplication(ctx, settings, logger, database, repositories)
}

func assembleApplication(ctx context.Context, settings config.Config, logger *slog.Logger, database *gorm.DB, repositories *persistence.Repositories) (*Application, error) {
	fail := func(buildErr error) (*Application, error) {
		if sqlDB, err := database.DB(); err == nil {
			_ = sqlDB.Close()
		}
		return nil, buildErr
	}
	storage := NewStorage(settings, repositories, logger)
	if err := prepareStorage(ctx, logger, repositories, storage); err != nil {
		return fail(err)
	}
	hasher := auth.NewArgon2PasswordHasher()
	tokens := auth.NewJWTService(settings.JWTSecret, settings.JWTAccessExpirySecs, settings.JWTRefreshExpirySecs)
	if err := seedAdmin(ctx, repositories, hasher, settings.AdminEmail, settings.AdminPassword); err != nil {
		return fail(err)
	}
	identifyNotifier, scrapeNotifier, checkNotifier := jobs.NewNotifier(), jobs.NewNotifier(), jobs.NewNotifier()
	hub := live.NewHub()
	queue := jobs.NewAnnouncingQueue(jobs.NewNotifyingQueue(repositories, identifyNotifier, scrapeNotifier, checkNotifier), hub)
	services := NewServices(settings, repositories, queue, hub, storage, hasher, tokens, logger)
	// Volumes going offline or coming back are recorded from now on; those already offline are
	// recorded once, so a webhook hears of a share that was not mounted at startup.
	storage.OnHealthChange(appstorage.RecordHealth(services.Audit))
	for _, status := range storage.Volumes() {
		if !status.Health.Online {
			appstorage.RecordHealth(services.Audit)(ctx, status.Volume, status.Health)
		}
	}
	pools := newJobPools(settings, queue, services, identifyNotifier, scrapeNotifier, checkNotifier)
	router, err := NewRouter(settings, services, logger)
	if err != nil {
		return fail(err)
	}
	return &Application{
		Config: settings, Database: database, Router: router, Logger: logger,
		JobQueue: queue, JobPools: pools, Identifier: services.Identifier, Live: hub,
		Maintenance: func(ctx context.Context) {
			var chores sync.WaitGroup
			chores.Go(func() { runDiscCompression(ctx, logger, services.Discs, services.DiscsUploaded) })
			watcher := appstorage.NewSpaceWatcher(settings.LowSpaceWarningBytes, storage.RoomForNewFiles, services.Audit)
			chores.Go(func() { watcher.Run(ctx) })
			chores.Go(func() { storage.RunHealthChecks(ctx) })
			chores.Go(func() { services.Drainer.Run(ctx) })
			chores.Go(func() { services.WebhookSender.Run(ctx) })
			chores.Go(func() { services.DATImporter.Run(ctx) })
			tasks := []maintenanceTask{
				indexPendingFiles(services.Discs),
				expireUploadSessions(services.Uploads),
				expireUploadParts(repositories),
				sweepUnreferencedFiles(repositories, storage),
				backfillThumbnails(services.ROMs),
				optimizeDatabase(repositories),
				pruneAudit(repositories, settings.AuditRetentionDays),
				pruneWebhookDeliveries(repositories),
				sampleStorage(services.StorageUsage),
				refreshDATs(services.DATImporter),
				movePlatforms(repositories, services.Verifier, services.Audit),
				checkUncheckedFiles(services.Verifier),
			}
			if services.BIOSList != nil {
				tasks = append(tasks, refreshBIOSList(services.BIOSList, services.BIOS))
			}
			runMaintenance(ctx, logger, tasks...)
			chores.Wait()
		},
	}, nil
}

func seedAdmin(ctx context.Context, users authfeature.UserRepository, hasher authfeature.PasswordHasher, email, password string) error {
	if email == "" && password == "" {
		return nil
	}
	email = strings.TrimSpace(email)
	password = strings.TrimSpace(password)
	if email == "" || password == "" {
		return fault.Internal(errors.New("admin credentials must both be set and non-empty"))
	}
	existing, err := users.FindByEmail(ctx, email)
	if err != nil || existing != nil {
		return err
	}
	passwordHash, err := hasher.Hash(password)
	if err != nil {
		return err
	}
	userID, err := id.New("usr")
	if err != nil {
		return fault.Internal(fmt.Errorf("generating admin id: %w", err))
	}
	return users.SaveUser(ctx, authdomain.User{
		ID: userID, Email: email, PasswordHash: passwordHash, Role: identity.RoleAdmin,
	})
}

// newJobPools splits the workers so nothing delays identifying new uploads: scraping, which waits
// on remote services, and checking stored files, which reads whole discs, have pools of their own.
// A zero scrape worker count (settings not loaded through config.Load) still runs one.
func newJobPools(settings config.Config, queue jobs.Enqueuer, services *Services, identifyNotifier, scrapeNotifier, checkNotifier *jobs.Notifier) []jobs.Pool {
	if services.Identifier != nil && services.Verifier != nil {
		services.Identifier.AfterIdentify(jobs.CheckAfterIdentify(queue, services.Verifier))
	}
	handlers := jobs.WithVerification(jobs.ROMPipeline(services.Identifier, queue, services.ROMs), fileChecks{services.Verifier, services.Discs})
	handlers = jobs.WithCHDRepair(handlers, services.Discs)
	scrapes := jobsdomain.KindFilter{Kinds: []string{jobsdomain.KindScrapeROM, jobsdomain.KindRescrapeROM}}
	checks := jobsdomain.KindFilter{Kinds: []string{jobsdomain.KindVerifyROM, jobsdomain.KindRepairCHD}}
	var failed func(context.Context, jobsdomain.Job, uint8, string)
	if services.Audit != nil {
		failed = jobs.RecordFailures(services.Audit, services.JobSubjects)
	}
	return []jobs.Pool{
		{
			Name: "identify", Workers: settings.WorkerCount, Handlers: handlers, Notifier: identifyNotifier,
			Kinds: jobsdomain.KindFilter{Kinds: slices.Concat(scrapes.Kinds, checks.Kinds), Exclude: true}, OnDeadLetter: failed,
		},
		{Name: "scrape", Workers: max(settings.ScrapeWorkerCount, 1), Handlers: handlers, Notifier: scrapeNotifier, Kinds: scrapes, OnDeadLetter: failed},
		{Name: "check", Workers: 1, Handlers: handlers, Notifier: checkNotifier, Kinds: checks, OnDeadLetter: failed},
	}
}

package factory

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/lcmps/retroxide/application/fault"
	appsettings "github.com/lcmps/retroxide/application/settings"
	"github.com/lcmps/retroxide/infrastructure/auth"
	"github.com/lcmps/retroxide/infrastructure/config"
	httpadapter "github.com/lcmps/retroxide/interface/http"
	"github.com/lcmps/retroxide/interface/http/i18n"
	"github.com/lcmps/retroxide/interface/web"
)

// downloadLinkLifetime bounds how long a signed download link stays usable; browsers open it at once.
const downloadLinkLifetime = time.Minute

// bulkDownloadLifetime is how long a page may take to submit a zip download, and to retry one.
const bulkDownloadLifetime = 10 * time.Minute

func NewRouter(settings config.Config, services *Services, logger *slog.Logger) (http.Handler, error) {
	locales, err := i18n.Catalogs()
	if err != nil {
		return nil, fault.Internal(fmt.Errorf("loading locale catalogs: %w", err))
	}
	dependencies := httpadapter.Dependencies{
		Uploads:       services.Uploads,
		ROMs:          services.ROMs,
		Libraries:     services.Libraries,
		Sessions:      services.Sessions,
		Clients:       services.Clients,
		Profiles:      services.Sessions,
		Users:         services.Users,
		Audit:         services.AuditLog,
		Jobs:          services.Jobs,
		Webhooks:      services.Webhooks,
		Storage:       services.StorageAdmin,
		DATs:          services.DATAdmin,
		DATCollection: services.DATCollection,
		Bulk:          services.Bulk,
		BulkDownloads: auth.NewBulkDownloadSigner(settings.JWTSecret, bulkDownloadLifetime),
		Settings:      appsettings.NewService(config.NewSettingsStore(config.FilePath(config.ProcessLookup), config.ProcessLookup, settings)).WithAudit(services.Audit),
		Authenticator: services.Authenticator,
		Live:          services.Live,
		DownloadLinks: auth.NewDownloadLinkSigner(settings.JWTSecret, downloadLinkLifetime),
		ImageLinks:    auth.CheckedImageLinks{Signer: services.ImageLinks, Users: services.Authenticator},
		Locales:       locales,
		Logger:        logger,
		Metrics:       metricsHandler(settings, services),
		CountResponse: services.Metrics.CountResponse,
	}
	// A nil *bios.Service must stay a nil interface, so the routes answer as unavailable.
	if services.BIOS != nil {
		dependencies.BIOS = services.BIOS
	}
	if services.Share != nil {
		dependencies.Share = services.Share
	}
	return httpadapter.NewRouter(dependencies, httpadapter.Options{
		MaxUploadBytes: settings.MaxUploadBytes,
		CORSOrigins:    settings.CORSAllowedOrigins,
		TrustedProxies: settings.TrustedProxies,
		Frontend:       web.New(),
	}), nil
}

// metricsHandler serves monitoring metrics when a metrics token is configured.
func metricsHandler(settings config.Config, services *Services) http.Handler {
	if settings.MetricsToken == "" {
		return nil
	}
	return services.Metrics.Handler(settings.MetricsToken)
}

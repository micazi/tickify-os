package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/data/pushrelay"
	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/data/sqlite"
	"github.com/micazi/tickify-os/internal/domain/usecases"
	"github.com/micazi/tickify-os/internal/server"
	"github.com/micazi/tickify-os/internal/server/web"
)

// Config configures the Tickify instance.
type Config struct {
	DataDir                    string
	DisableEmbeddedDashboard   bool
	ExternalDashboardURL       string
	AdminUser                  string
	AdminPassword              string
	SecretKey                  string
	ServerTitle                string
	IsReverseProxied           bool
	DisableAdminLoginRateLimit bool
	// PushRelayURL overrides the default push relay; empty keeps the default.
	PushRelayURL string
	Logger       *logging.Logger
}

// App owns the SQLite store, watchdog, and HTTP server.
type App struct {
	dataDir        string
	logger         *logging.Logger
	store          *sqlite.Store
	hub            *realtime.Hub
	useCases       *usecases.Bundle
	srv            *server.Server
	watchdogCancel context.CancelFunc
	watchdogDone   chan struct{}
	pushCancel     context.CancelFunc
	pushDone       chan struct{}
	shutdownOnce   sync.Once
	closeOnce      sync.Once
	closeErr       error
}

// New opens/provisions the local SQLite database and builds the App.
func New(cfg Config) (*App, error) {
	distFS, err := web.DistFS()
	if err != nil {
		return nil, fmt.Errorf("load dashboard assets: %w", err)
	}
	return newWithAssets(cfg, distFS)
}

func newWithAssets(cfg Config, distFS fs.FS) (*App, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = logging.NewNop()
	}
	if cfg.DataDir == "" || cfg.AdminUser == "" || cfg.AdminPassword == "" || len(cfg.SecretKey) < 32 {
		return nil, fmt.Errorf("data directory, admin credentials, and a secret key of at least 32 characters are required")
	}
	var allowedOrigin string
	if cfg.DisableEmbeddedDashboard {
		origin, err := config.ParseDashboardOrigin(cfg.ExternalDashboardURL)
		if err != nil {
			return nil, err
		}
		allowedOrigin = origin
	}
	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	store, err := sqlite.OpenWithLogger(cfg.DataDir, logger)
	if err != nil {
		return nil, err
	}

	hub := realtime.NewHub()

	var servedDashboard fs.FS
	if !cfg.DisableEmbeddedDashboard {
		servedDashboard = distFS
	}

	uc := usecases.New(
		store,
		usecases.WithEventPublisher(hub),
		usecases.WithPushGateway(pushrelay.New(config.Version())),
		usecases.WithRelayURL(cfg.PushRelayURL),
		usecases.WithHistoryPublisher(hub),
		usecases.WithDecisionWaiter(hub.DecisionWaiter()),
		usecases.WithShutdownChannel(hub.Done()),
		usecases.WithSecretKey(cfg.SecretKey),
		usecases.WithAdminLoginRateLimit(!cfg.DisableAdminLoginRateLimit),
	)
	uc.Push.OnError(func(op string, err error) {
		logger.Warn(logging.CategoryLifecycle, "push relay delivery problem", slog.String("op", op), slog.Any("error", err))
	})
	if err := uc.Admin.Bootstrap(context.Background(), cfg.AdminUser, cfg.AdminPassword); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("bootstrap administrator: %w", err)
	}

	app := &App{
		dataDir:      cfg.DataDir,
		logger:       logger,
		store:        store,
		hub:          hub,
		useCases:     uc,
		watchdogDone: make(chan struct{}),
	}

	srv, err := server.New(server.Config{
		UseCases:                 uc,
		Hub:                      hub,
		Logger:                   logger,
		DashboardFS:              servedDashboard,
		LogoFS:                   distFS,
		AllowedOrigin:            allowedOrigin,
		ServerTitle:              cfg.ServerTitle,
		IsReverseProxied:         cfg.IsReverseProxied,
		DisableEmbeddedDashboard: cfg.DisableEmbeddedDashboard,
	})
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	app.srv = srv

	wdCtx, wdCancel := context.WithCancel(context.Background())
	app.watchdogCancel = wdCancel
	go app.runWatchdog(wdCtx)

	pushCtx, pushCancel := context.WithCancel(context.Background())
	app.pushCancel = pushCancel
	app.pushDone = make(chan struct{})
	go func() {
		defer close(app.pushDone)
		uc.Push.Run(pushCtx)
	}()

	logger.Info(logging.CategoryLifecycle, "tickify application initialized",
		slog.String("username", cfg.AdminUser),
		slog.Bool("embedded_dashboard", !cfg.DisableEmbeddedDashboard),
		slog.Bool("reverse_proxied", cfg.IsReverseProxied),
		slog.Bool("admin_login_rate_limit", !cfg.DisableAdminLoginRateLimit),
	)
	if cfg.IsReverseProxied {
		logger.Warn(logging.CategorySecurity, "reverse proxy mode enabled; ensure the proxy overwrites X-Forwarded-Proto and Host/X-Forwarded-Host, disables SSE buffering on /api/v1/stream, and keeps Tickify unreachable from untrusted clients")
	}
	if cfg.DisableAdminLoginRateLimit {
		logger.Warn(logging.CategorySecurity, "admin login rate limiting disabled; ensure login attempts are protected at the network or reverse-proxy layer")
	}

	return app, nil
}

// Handler returns the root HTTP handler.
func (a *App) Handler() http.Handler { return a.srv.Handler() }

// BeginShutdown stops the background watchdog, closes SSE streams, and signals
// awaiting Decisions to exit with 503 without cancelling them.
func (a *App) BeginShutdown() {
	a.shutdownOnce.Do(func() {
		a.logger.Info(logging.CategoryLifecycle, "tickify shutdown initiated")
		if a.watchdogCancel != nil {
			a.watchdogCancel()
			<-a.watchdogDone
		}
		if a.pushCancel != nil {
			a.pushCancel()
			<-a.pushDone
		}
		if a.srv != nil {
			a.srv.BeginShutdown()
		}
	})
}

// Close stops background work (if not already stopped) and closes the database.
func (a *App) Close() error {
	a.BeginShutdown()
	a.closeOnce.Do(func() {
		a.closeErr = a.store.Close()
	})
	return a.closeErr
}

func (a *App) runWatchdog(ctx context.Context) {
	defer close(a.watchdogDone)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	progressTicks := 0
	for {
		select {
		case <-ticker.C:
			if err := a.useCases.Decisions.ExpirePending(ctx); err != nil && ctx.Err() == nil {
				a.logger.Error(logging.CategoryWatchdog, "decision watchdog failed", slog.Any("error", err))
			}
			progressTicks++
			if progressTicks >= 15 {
				progressTicks = 0
				expired, err := a.useCases.Progress.ExpireStale(ctx)
				if err != nil && ctx.Err() == nil {
					a.logger.Error(logging.CategoryWatchdog, "progress watchdog failed", slog.Any("error", err))
				} else if len(expired) > 0 {
					a.logger.Debug(logging.CategoryWatchdog, "expired stale progress ticks", slog.Int("count", len(expired)))
				}
			}
		case <-ctx.Done():
			return
		}
	}
}

// ResetAdminSecurity restores the bootstrap password, clears 2FA, and revokes existing sessions.
func ResetAdminSecurity(dataDir, password string) error {
	return ResetAdminSecurityWithLogger(dataDir, password, nil)
}

// ResetAdminSecurityWithLogger restores the bootstrap password, clears 2FA, revokes
// existing sessions, and emits structured security/persistence logs.
func ResetAdminSecurityWithLogger(dataDir, password string, logger *logging.Logger) error {
	if logger == nil {
		logger = logging.NewNop()
	}
	store, err := sqlite.OpenWithLogger(dataDir, logger)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := usecases.New(store).Admin.ResetSecurity(context.Background(), password); err != nil {
		logger.Error(logging.CategorySecurity, "admin security reset failed", slog.Any("error", err))
		return err
	}
	logger.Info(logging.CategorySecurity, "administrator password and 2FA reset; existing sessions and connected devices revoked")
	return nil
}

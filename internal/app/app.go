package app

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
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
	// RelayRefreshEvery replaces how often the relay status is checked, delaying
	// the first check by a random part of it; zero keeps the default.
	RelayRefreshEvery time.Duration
	// Server, when set, serves this instance in place of a new one; the
	// dashboard, origin and proxy settings then come from it.
	Server *server.Server
	Logger *logging.Logger
}

// App owns the SQLite store, watchdog, and HTTP server.
type App struct {
	dataDir        string
	logger         *logging.Logger
	store          *sqlite.Store
	hub            *realtime.Hub
	useCases       *usecases.Bundle
	srv            *server.Server
	handler        atomic.Pointer[http.Handler]
	watchdogCancel context.CancelFunc
	watchdogDone   chan struct{}
	pushCancel     context.CancelFunc
	pushAbort      context.CancelFunc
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

	app.srv = cfg.Server
	if app.srv == nil {
		app.srv, err = server.New(server.Config{
			Logger:                   logger,
			DashboardFS:              servedDashboard,
			LogoFS:                   distFS,
			AllowedOrigin:            allowedOrigin,
			IsReverseProxied:         cfg.IsReverseProxied,
			DisableEmbeddedDashboard: cfg.DisableEmbeddedDashboard,
		})
		if err != nil {
			_ = store.Close()
			return nil, err
		}
	}
	if err := app.bind(cfg.ServerTitle); err != nil {
		_ = store.Close()
		return nil, err
	}

	wdCtx, wdCancel := context.WithCancel(context.Background())
	app.watchdogCancel = wdCancel
	go app.runWatchdog(wdCtx)

	pushCtx, pushCancel := context.WithCancel(context.Background())
	sendCtx, sendCancel := context.WithCancel(context.Background())
	app.pushCancel = pushCancel
	app.pushAbort = sendCancel
	app.pushDone = make(chan struct{})
	go func() {
		defer close(app.pushDone)
		uc.Push.Run(pushCtx, sendCtx, cfg.RelayRefreshEvery)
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

// Handler returns the root HTTP handler. It stays valid across SetServerTitle.
func (a *App) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		(*a.handler.Load()).ServeHTTP(w, r)
	})
}

// SetServerTitle changes the title served to requests that start from now on.
func (a *App) SetServerTitle(title string) {
	if err := a.bind(title); err != nil {
		a.logger.Error(logging.CategoryLifecycle, "server title change failed", slog.Any("error", err))
	}
}

func (a *App) bind(title string) error {
	handler, err := a.srv.Bind(server.Runtime{UseCases: a.useCases, Hub: a.hub, ServerTitle: title})
	if err != nil {
		return err
	}
	a.handler.Store(&handler)
	return nil
}

// BeginShutdown closes SSE streams and signals awaiting Decisions to exit with
// 503 without cancelling them. Background work runs until Close, so that requests
// still in progress are handled in full.
func (a *App) BeginShutdown() {
	a.shutdownOnce.Do(func() {
		a.logger.Info(logging.CategoryLifecycle, "tickify shutdown initiated")
		a.hub.Close()
	})
}

// Close stops background work and closes the database. Call it once requests
// have finished. It waits for a push send in progress and keeps unsent alerts
// for the next start.
func (a *App) Close() error { return a.CloseContext(context.Background()) }

// CloseContext is Close with a limit on that wait: a send still in progress when
// ctx ends is cut off, stays queued, and may be delivered twice.
func (a *App) CloseContext(ctx context.Context) error {
	a.BeginShutdown()
	a.closeOnce.Do(func() {
		a.watchdogCancel()
		<-a.watchdogDone
		a.pushCancel()
		select {
		case <-a.pushDone:
		case <-ctx.Done():
			a.pushAbort()
			<-a.pushDone
		}
		a.pushAbort()
		a.closeErr = a.store.Close()
	})
	return a.closeErr
}

func (a *App) runWatchdog(ctx context.Context) {
	defer close(a.watchdogDone)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	progressTicks, panics := 0, 0
	guard := func(step func()) {
		err := usecases.Recover(step)
		if err == nil {
			panics = 0
			return
		}
		panics++
		_ = usecases.Recover(func() {
			a.logger.Error(logging.CategoryWatchdog, "watchdog panicked", slog.Any("error", err))
		})
		select {
		case <-ctx.Done():
		case <-time.After(usecases.PanicDelay(panics)):
		}
	}
	for {
		select {
		case <-ticker.C:
			guard(func() {
				if err := a.useCases.Decisions.ExpirePending(ctx); err != nil && ctx.Err() == nil {
					a.logger.Error(logging.CategoryWatchdog, "decision watchdog failed", slog.Any("error", err))
				}
			})
			progressTicks++
			if progressTicks >= 15 {
				progressTicks = 0
				guard(func() {
					expired, err := a.useCases.Progress.ExpireStale(ctx)
					if err != nil && ctx.Err() == nil {
						a.logger.Error(logging.CategoryWatchdog, "progress watchdog failed", slog.Any("error", err))
					} else if len(expired) > 0 {
						a.logger.Debug(logging.CategoryWatchdog, "expired stale progress ticks", slog.Int("count", len(expired)))
					}
				})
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

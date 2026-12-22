// Tickify - Self-hostable notification engine
// Copyright (C) 2026 Michael Aziz (Micazi) <https://micazi.dev>
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/micazi/tickify-os/internal/app"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
)

const stopTimeout = 9 * time.Second

func main() {
	bootstrapLogger := logging.New(logging.Config{
		Level:  logging.LevelInfo,
		Format: logging.FormatJSON,
		Output: os.Stderr,
	})

	cfg, err := config.Load()
	if err != nil {
		bootstrapLogger.Error(logging.CategoryLifecycle, "configuration load failed", slog.Any("error", err))
		os.Exit(1)
	}

	logLevel, err := logging.ParseLevel(cfg.LogLevel)
	if err != nil {
		bootstrapLogger.Error(logging.CategoryLifecycle, "invalid log level", slog.Any("error", err))
		os.Exit(1)
	}
	logFormat, err := logging.ParseFormat(cfg.LogFormat)
	if err != nil {
		bootstrapLogger.Error(logging.CategoryLifecycle, "invalid log format", slog.Any("error", err))
		os.Exit(1)
	}
	logger := logging.New(logging.Config{
		Level:        logLevel,
		Format:       logFormat,
		Output:       os.Stderr,
		RedactValues: []string{cfg.AdminPassword, cfg.SecretKey},
	})
	if strings.TrimSpace(os.Getenv("SECURE_COOKIES_ENABLED")) != "" {
		logger.Warn(logging.CategoryLifecycle, "SECURE_COOKIES_ENABLED is removed and ignored; session cookies are automatically marked Secure over HTTPS when IS_REVERSE_PROXIED=true and X-Forwarded-Proto=https")
	}

	if len(os.Args) > 1 {
		if len(os.Args) == 3 && os.Args[1] == "admin" && os.Args[2] == "reset" {
			if err := app.ResetAdminSecurityWithLogger(cfg.DataDir, cfg.AdminPassword, logger); err != nil {
				logger.Error(logging.CategoryLifecycle, "admin reset failed", slog.Any("error", err))
				os.Exit(1)
			}
			logger.Info(logging.CategoryLifecycle, "administrator password and 2FA reset; existing sessions and connected devices revoked")
			return
		}
		logger.Error(logging.CategoryLifecycle, "usage: tickify [admin reset]")
		os.Exit(1)
	}

	instance, err := app.New(app.Config{
		DataDir:                    cfg.DataDir,
		AdminUser:                  cfg.AdminUser,
		AdminPassword:              cfg.AdminPassword,
		DisableEmbeddedDashboard:   !cfg.EnableEmbeddedDashboard,
		ExternalDashboardURL:       cfg.ExternalDashboardURL,
		SecretKey:                  cfg.SecretKey,
		ServerTitle:                cfg.ServerTitle,
		IsReverseProxied:           cfg.IsReverseProxied,
		DisableAdminLoginRateLimit: !cfg.RateLimitAdminLogin,
		PushRelayURL:               cfg.PushRelayURL,
		Logger:                     logger,
	})
	if err != nil {
		logger.Error(logging.CategoryLifecycle, "application initialization failed", slog.Any("error", err))
		os.Exit(1)
	}
	httpServer := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           instance.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	closeUnusedConnectionsOnShutdown(httpServer)
	listener, err := net.Listen("tcp", httpServer.Addr)
	if err != nil {
		logger.Error(logging.CategoryLifecycle, "failed to listen", slog.String("addr", httpServer.Addr), slog.Any("error", err))
		os.Exit(1)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	// Carries the stop deadline once no more requests are being served.
	drained := make(chan time.Time, 1)
	go func() {
		sig := <-stop
		logger.Info(logging.CategoryLifecycle, "shutdown signal received", slog.String("signal", sig.String()))
		// One budget for requests and the push send in progress, inside the ten
		// seconds that container runtimes allow by default.
		deadline := time.Now().Add(stopTimeout)
		instance.BeginShutdown()
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			logger.Error(logging.CategoryLifecycle, "shutdown server failed", slog.Any("error", err))
			if closeErr := httpServer.Close(); closeErr != nil {
				logger.Error(logging.CategoryLifecycle, "close server failed", slog.Any("error", closeErr))
			}
		}
		drained <- deadline
	}()

	logger.Info(logging.CategoryLifecycle, "Tickify self-hosted server listening", slog.String("addr", "http://"+listener.Addr().String()))
	if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error(logging.CategoryLifecycle, "http server serve failed", slog.Any("error", err))
		os.Exit(1)
	}
	// Serve returns as soon as shutdown starts, so wait for it before closing.
	ctx, cancel := context.WithDeadline(context.Background(), <-drained)
	defer cancel()
	if err := instance.CloseContext(ctx); err != nil {
		logger.Error(logging.CategoryLifecycle, "application close failed", slog.Any("error", err))
	}
}

// closeUnusedConnectionsOnShutdown closes connections that have sent no request
// when shutdown starts. Shutdown otherwise waits five seconds for each, and
// browsers often open spare ones.
func closeUnusedConnectionsOnShutdown(server *http.Server) {
	var unused sync.Map
	server.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateNew {
			unused.Store(conn, struct{}{})
		} else {
			unused.Delete(conn)
		}
	}
	server.RegisterOnShutdown(func() {
		unused.Range(func(conn, _ any) bool {
			_ = conn.(net.Conn).Close()
			return true
		})
	})
}

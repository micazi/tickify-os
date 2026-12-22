package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
)

// Config configures the Tickify HTTP server.
type Config struct {
	Logger *logging.Logger

	// DashboardFS serves the built web dashboard at /, /assets/, and favicon paths when non-nil.
	DashboardFS fs.FS
	// LogoFS provides default bundled logos when custom logos are not uploaded.
	LogoFS fs.FS

	AllowedOrigin            string
	IsReverseProxied         bool
	DisableEmbeddedDashboard bool
}

// Server holds the compiled routes and presentation settings. It holds no
// instance state; Bind supplies that per request.
type Server struct {
	config                    Config
	mux                       *recordingMux
	logger                    *logging.Logger
	handler                   http.Handler
	warnMissingForwardedProto sync.Once
	streamKeepaliveInterval   time.Duration
}

// New constructs a Tickify HTTP server with one compiled Huma OpenAPI surface.
func New(cfg Config) (*Server, error) {
	if cfg.AllowedOrigin != "" {
		origin, err := config.ParseDashboardOrigin(cfg.AllowedOrigin)
		if err != nil {
			return nil, err
		}
		cfg.AllowedOrigin = origin
	}

	logger := cfg.Logger
	if logger == nil {
		logger = logging.NewNop()
	}

	s := &Server{
		config:                  cfg,
		logger:                  logger,
		streamKeepaliveInterval: 15 * time.Second,
	}

	mux := newRecordingMux()
	s.mux = mux
	publicAPI := newPublicAPI(mux)

	internalConfig := huma.DefaultConfig("Tickify dashboard API", config.Version())
	internalConfig.OpenAPIPath = ""
	internalConfig.DocsPath = ""
	internalConfig.SchemasPath = ""
	internalConfig.CreateHooks = nil
	internalAPI := humago.New(mux, internalConfig)

	s.registerRoutes(mux, publicAPI, internalAPI)
	s.handler = requireRuntime(s.withDashboardOrigin(mux))
	return s, nil
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	page, err := fs.ReadFile(s.config.DashboardFS, "index.html")
	if err != nil {
		s.logger.Error(logging.CategoryHTTP, "failed to read dashboard index", slog.Any("error", err))
		http.Error(w, "dashboard unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(page)
}

func (s *Server) favicon(w http.ResponseWriter, r *http.Request) {
	icon, err := fs.ReadFile(s.config.DashboardFS, "favicon-32-light.png")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(icon)
}

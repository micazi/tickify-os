package server

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

func (s *Server) registerRoutes(mux *http.ServeMux, publicAPI, internalAPI huma.API) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})

	s.registerPublicRoutes(publicAPI)
	s.registerDashboardRoutes(internalAPI)
	s.registerAdminRoutes(mux, internalAPI)
	s.registerDeviceRoutes(internalAPI)
	s.registerPushRoutes(internalAPI)
	documentPublicAPI(publicAPI)

	mux.HandleFunc("GET /api/v1/stream", s.streamHandler())

	if s.config.DashboardFS != nil {
		staticFiles := http.FileServer(http.FS(s.config.DashboardFS))
		mux.Handle("GET /assets/", staticFiles)
		mux.Handle("GET /favicon-32-light.png", staticFiles)
		mux.Handle("GET /favicon-32-dark.png", staticFiles)
		mux.Handle("GET /apple-touch-icon.png", staticFiles)
		mux.HandleFunc("GET /favicon.ico", s.favicon)
		mux.HandleFunc("GET /", s.index)
	}
}

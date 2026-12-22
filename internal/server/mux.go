package server

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// recordingMux is an http.ServeMux that remembers every route registered on it,
// which http.ServeMux cannot list itself.
type recordingMux struct {
	mux      *http.ServeMux
	patterns []string
}

func newRecordingMux() *recordingMux { return &recordingMux{mux: http.NewServeMux()} }

func (m *recordingMux) Handle(pattern string, handler http.Handler) {
	if path, ok := strings.CutPrefix(pattern, "GET "); ok && strings.HasPrefix(path, "/openapi") {
		handler = warmedOnce(path, handler)
	}
	m.mux.Handle(pattern, handler)
	m.patterns = append(m.patterns, pattern)
}

func (m *recordingMux) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	m.Handle(pattern, http.HandlerFunc(handler))
}

func (m *recordingMux) ServeHTTP(w http.ResponseWriter, r *http.Request) { m.mux.ServeHTTP(w, r) }

// Pattern returns the route that matches r, as "METHOD /path", or "" for none.
func (s *Server) Pattern(r *http.Request) string {
	_, pattern := s.mux.mux.Handler(r)
	if !slices.Contains(s.mux.patterns, pattern) {
		return ""
	}
	return pattern
}

// Routes returns every registered route, as "METHOD /path".
func (s *Server) Routes() []string { return slices.Clone(s.mux.patterns) }

// warmedOnce completes one request of its own before serving any other: the API
// library fills its cache of each API description on first request without
// synchronisation. If that request panics, so does every later one.
func warmedOnce(path string, next http.Handler) http.Handler {
	warm := sync.OnceFunc(func() {
		next.ServeHTTP(discardResponse{}, &http.Request{Method: http.MethodGet, URL: &url.URL{Path: path}})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		warm()
		next.ServeHTTP(w, r)
	})
}

type discardResponse struct{}

func (discardResponse) Header() http.Header         { return http.Header{} }
func (discardResponse) Write(b []byte) (int, error) { return len(b), nil }
func (discardResponse) WriteHeader(int)             {}

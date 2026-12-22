package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func routerWithoutRuntime(t *testing.T, dashboard bool) *Server {
	t.Helper()
	cfg := Config{}
	if dashboard {
		cfg.DashboardFS = fstest.MapFS{"index.html": {Data: []byte("ok")}}
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("New without use cases: %v", err)
	}
	return s
}

func goldenRoutes(t *testing.T, name string) []string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// requestFor builds a request that matches a "METHOD /path" route.
func requestFor(route string) *http.Request {
	method, path, _ := strings.Cut(route, " ")
	for _, name := range []string{"{id}", "{external_id}", "{name}", "{mode}", "{schema}"} {
		path = strings.ReplaceAll(path, name, "x")
	}
	return httptest.NewRequest(method, path, nil)
}

// The route list is the baseline's, including the routes that the API
// library registers itself.
func TestRoutesMatchTheGoldenList(t *testing.T) {
	for name, dashboard := range map[string]bool{"routes.txt": false, "routes_dashboard.txt": true} {
		t.Run(name, func(t *testing.T) {
			got := slices.Clone(routerWithoutRuntime(t, dashboard).Routes())
			slices.Sort(got)
			if want := goldenRoutes(t, name); !slices.Equal(got, want) {
				t.Errorf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func TestPatternNamesTheMatchedRoute(t *testing.T) {
	s := routerWithoutRuntime(t, false)
	for _, route := range goldenRoutes(t, "routes.txt") {
		if got := s.Pattern(requestFor(route)); got != route {
			t.Errorf("Pattern(%q) = %q", route, got)
		}
	}
	for _, unknown := range []string{"GET /nope", "GET /api/v1/nope", "PATCH /healthz"} {
		if got := s.Pattern(requestFor(unknown)); got != "" {
			t.Errorf("Pattern(%q) = %q, want none", unknown, got)
		}
	}
}

// Without a runtime every route answers 503.
//
// unbound is the one test seam: the compiled routes, with no runtime attached to
// the request. Bind is the only exported way to serve.
func TestUnboundRequestsAnswer503(t *testing.T) {
	s := routerWithoutRuntime(t, true)
	handler := s.unbound()
	for _, route := range goldenRoutes(t, "routes_dashboard.txt") {
		r := requestFor(route)
		r.Header.Set("Authorization", "Bearer tkd_x")
		r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "x"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status=%d, want 503", route, w.Code)
		}
	}
}

// Bind needs both use cases and a hub.
func TestBindRejectsMissingParts(t *testing.T) {
	s := routerWithoutRuntime(t, false)
	uc, hub := usecases.New(newFakeStore()), realtime.NewHub()
	defer hub.Close()
	for name, rt := range map[string]Runtime{
		"nothing":      {},
		"no use cases": {Hub: hub},
		"no hub":       {UseCases: uc},
	} {
		if handler, err := s.Bind(rt); err == nil || handler != nil {
			t.Errorf("%s: handler=%v err=%v, want an error and no handler", name, handler, err)
		}
	}
	handler, err := s.Bind(Runtime{UseCases: uc, Hub: hub})
	if err != nil || handler == nil {
		t.Fatalf("Bind complete runtime: %v", err)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK {
		t.Errorf("bound /healthz=%d", w.Code)
	}
}

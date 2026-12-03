package app

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedOpenAPIContainsOnlyTickerOperations(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	want := map[string]map[string]string{
		"/api/v1/notify":                 {"post": "create-notification"},
		"/api/v1/progress/{external_id}": {"put": "update-progress", "get": "get-progress"},
		"/api/v1/decide":                 {"post": "create-decision"},
		"/api/v1/decisions/{id}":         {"get": "get-decision", "delete": "cancel-decision"},
	}
	for _, path := range []string{"/openapi.json", "/openapi-3.0.json"} {
		t.Run(path, func(t *testing.T) {
			w := request(t, s, http.MethodGet, path, nil, nil, "")
			if w.Code != http.StatusOK {
				t.Fatalf("spec status=%d: %s", w.Code, w.Body.String())
			}
			var spec struct {
				Paths map[string]map[string]struct {
					OperationID string `json:"operationId"`
					Parameters  []struct {
						In string `json:"in"`
					} `json:"parameters"`
				} `json:"paths"`
				Security   []map[string][]string `json:"security"`
				Components struct {
					Schemas         map[string]json.RawMessage `json:"schemas"`
					SecuritySchemes map[string]struct {
						Type   string `json:"type"`
						Scheme string `json:"scheme"`
					} `json:"securitySchemes"`
				} `json:"components"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
				t.Fatal(err)
			}
			if len(spec.Paths) != len(want) {
				t.Errorf("published path count=%d, want %d", len(spec.Paths), len(want))
			}
			for route, methods := range want {
				if len(spec.Paths[route]) != len(methods) {
					t.Errorf("unexpected methods for %s: %v", route, spec.Paths[route])
				}
				for method, id := range methods {
					op := spec.Paths[route][method]
					if op.OperationID != id {
						t.Errorf("%s %s: operation=%q, want %q", method, route, op.OperationID, id)
					}
					for _, parameter := range op.Parameters {
						if parameter.In == "cookie" {
							t.Errorf("%s %s documents an internal session cookie", method, route)
						}
					}
				}
			}
			for name := range spec.Components.Schemas {
				for _, internal := range []string{"session", "account", "appearance", "recovery", "setup", "confirminput", "colorinput", "createdticker", "tickerlist", "feed", "responddecision", "topic", "device", "pairing"} {
					if strings.Contains(strings.ToLower(name), internal) {
						t.Errorf("internal schema published: %s", name)
					}
				}
			}
			scheme := spec.Components.SecuritySchemes["tickerKey"]
			if scheme.Type != "http" || scheme.Scheme != "bearer" || len(spec.Security) != 1 {
				t.Fatalf("Ticker Key bearer authentication missing: scheme=%+v security=%v", scheme, spec.Security)
			}
			if _, ok := spec.Security[0]["tickerKey"]; !ok {
				t.Error("Ticker Key security requirement missing")
			}
		})
	}
	for _, path := range []string{"/openapi.yaml", "/openapi-3.0.yaml"} {
		w := request(t, s, http.MethodGet, path, nil, nil, "")
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "create-notification") || strings.Contains(w.Body.String(), "/api/v1/session") || strings.Contains(w.Body.String(), "/api/v1/admin/") || strings.Contains(w.Body.String(), "Appearance:") {
			t.Errorf("%s does not match the public API boundary: status=%d", path, w.Code)
		}
	}
	docs := request(t, s, http.MethodGet, "/docs", nil, nil, "")
	if docs.Code != http.StatusOK || !strings.Contains(docs.Body.String(), "/openapi.yaml") {
		t.Errorf("docs do not reference the public spec: %d", docs.Code)
	}
	privateSchema := request(t, s, http.MethodGet, "/schemas/SessionInputBody.json", nil, nil, "")
	// Huma returns JSON null for names absent from its published registry.
	if strings.TrimSpace(privateSchema.Body.String()) != "null" {
		t.Errorf("internal schema is served: %s", privateSchema.Body.String())
	}
}

func TestUndocumentedDashboardEndpointsRemainAvailable(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	createTicker(t, s, cookie)
	for _, path := range []string{"/api/v1/tickers", "/api/v1/feed", "/api/v1/admin/account", "/api/v1/admin/sessions", "/api/v1/appearance"} {
		w := request(t, s, http.MethodGet, path, nil, cookie, "")
		if w.Code != http.StatusOK {
			t.Errorf("%s status=%d: %s", path, w.Code, w.Body.String())
		}
	}
	w := request(t, s, http.MethodPut, "/api/v1/admin/appearance/colors", map[string]string{"light_primary": "#336699", "dark_primary": "#99ccff"}, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("theme update status=%d: %s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodGet, "/api/v1/admin/account", nil, nil, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("account authentication changed: %d", w.Code)
	}
}

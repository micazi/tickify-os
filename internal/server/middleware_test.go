package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
)

// httptest.NewRequest targets host example.com, so the embedded API origin is http://example.com.
const embeddedOrigin = "http://example.com"
const externalOrigin = "https://dash.example.test"

func TestEmbeddedDashboardOriginPolicy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		method  string
		path    string
		secure  bool
		origins []string
		want    int
	}{
		// POST /api/v1/tickers without a cookie answers 401 once the origin check passes.
		{"write without Origin reaches the handler", http.MethodPost, "/api/v1/tickers", false, nil, http.StatusUnauthorized},
		{"same-origin write reaches the handler", http.MethodPost, "/api/v1/tickers", false, []string{embeddedOrigin}, http.StatusUnauthorized},
		{"cross-origin write is forbidden", http.MethodPost, "/api/v1/tickers", false, []string{"https://evil.test"}, http.StatusForbidden},
		{"scheme mismatch is forbidden", http.MethodPost, "/api/v1/tickers", false, []string{"https://example.com"}, http.StatusForbidden},
		{"repeated Origin headers are forbidden", http.MethodPost, "/api/v1/tickers", false, []string{embeddedOrigin, embeddedOrigin}, http.StatusForbidden},
		{"null Origin is forbidden", http.MethodDelete, "/api/v1/tickers/x", false, []string{"null"}, http.StatusForbidden},
		{"cross-origin read is not origin-checked", http.MethodGet, "/api/v1/tickers", false, []string{"https://evil.test"}, http.StatusUnauthorized},
		{"https expects an https origin", http.MethodPost, "/api/v1/tickers", true, []string{embeddedOrigin}, http.StatusForbidden},
		{"https accepts the https origin", http.MethodPost, "/api/v1/tickers", true, []string{"https://example.com"}, http.StatusUnauthorized},
		{"non-API paths bypass the origin check", http.MethodPost, "/not-api", false, []string{"https://evil.test"}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newUnitServer(t, func(c *Config) { c.IsReverseProxied = tc.secure })
			opts := make([]requestOption, 0, len(tc.origins)+1)
			if tc.secure {
				opts = append(opts, withHeader("X-Forwarded-Proto", "https"))
			}
			for _, origin := range tc.origins {
				opts = append(opts, withHeader("Origin", origin))
			}
			w := ts.do(tc.method, tc.path, `{"name":"Build"}`, opts...)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("embedded mode must not emit CORS headers, got Allow-Origin %q", got)
			}
			if slices.Contains(w.Header().Values("Vary"), "Origin") {
				t.Error("embedded mode must not vary on Origin")
			}
		})
	}
}

func TestRequestOriginIsExposedToHandlers(t *testing.T) {
	ts := newUnitServer(t, func(c *Config) { c.IsReverseProxied = true })
	w := ts.do(http.MethodGet, "/api/v1/admin/system", "",
		withCookie(ts.validSession("origin")),
		withHeader("X-Forwarded-Proto", "https"),
	)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"https://example.com"`) {
		t.Fatalf("system response does not report the computed public origin: %s", w.Body)
	}
}

func TestReverseProxyOriginAndSecureCookies(t *testing.T) {
	t.Run("disabled ignores forwarded headers", func(t *testing.T) {
		ts := newUnitServer(t, func(c *Config) { c.IsReverseProxied = false })
		w := ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"Build"}`,
			withHeader("Origin", "https://proxy.example.com"),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 when reverse proxy trust is disabled", w.Code)
		}

		sys := ts.do(http.MethodGet, "/api/v1/admin/system", "",
			withCookie(ts.validSession("direct")),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		if sys.Code != http.StatusOK || !strings.Contains(sys.Body.String(), `"http://example.com"`) {
			t.Fatalf("system response = %d %s, want http://example.com", sys.Code, sys.Body)
		}

		ctx := ts.Server.withRequestOriginContext(http.MethodPost, "/api/v1/session/logout",
			withHeader("X-Forwarded-Proto", "https"),
		)
		cookie := ts.Server.cookieAttributes(ctx)
		if cookie.Secure {
			t.Fatalf("expected non-Secure cookie when reverse proxy disabled, got %+v", cookie)
		}
	})

	t.Run("enabled trusts valid forwarded proto and host and marks cookies secure", func(t *testing.T) {
		ts := newUnitServer(t, func(c *Config) {
			c.IsReverseProxied = true
		})
		w := ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"Build"}`,
			withHeader("Origin", "https://proxy.example.com"),
			withHeader("X-Forwarded-Proto", "HTTPS"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401 (origin accepted, auth checked): %s", w.Code, w.Body)
		}

		mismatch := ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"Build"}`,
			withHeader("Origin", "http://example.com"),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		if mismatch.Code != http.StatusForbidden {
			t.Fatalf("mismatched origin status = %d, want 403", mismatch.Code)
		}

		sys := ts.do(http.MethodGet, "/api/v1/admin/system", "",
			withCookie(ts.validSession("proxied")),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		if sys.Code != http.StatusOK || !strings.Contains(sys.Body.String(), `"https://proxy.example.com"`) {
			t.Fatalf("system response = %d %s, want https://proxy.example.com", sys.Code, sys.Body)
		}

		ctx := ts.Server.withRequestOriginContext(http.MethodPost, "/api/v1/session/logout",
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("X-Forwarded-Host", "proxy.example.com"),
		)
		cookie := ts.Server.cookieAttributes(ctx)
		if !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("expected Secure Lax cookie, got %+v", cookie)
		}
	})

	t.Run("external dashboard gets SameSite=None when proxied over https", func(t *testing.T) {
		ts := newUnitServer(t, func(c *Config) {
			c.IsReverseProxied = true
			c.DisableEmbeddedDashboard = true
			c.AllowedOrigin = externalOrigin
		})
		ctx := ts.Server.withRequestOriginContext(http.MethodPost, "/api/v1/session/logout",
			withHeader("Origin", externalOrigin),
			withHeader("X-Forwarded-Proto", "https"),
		)
		cookie := ts.Server.cookieAttributes(ctx)
		if !cookie.Secure || cookie.SameSite != http.SameSiteNoneMode {
			t.Fatalf("expected Secure SameSite=None cookie, got %+v", cookie)
		}
	})

	t.Run("direct TLS sets https origin and Secure cookies even when reverse proxy disabled", func(t *testing.T) {
		ts := newUnitServer(t, func(c *Config) {
			c.IsReverseProxied = false
		})
		req := httptest.NewRequest(http.MethodPost, "https://example.com/api/v1/session/logout", nil)
		req.TLS = &tls.ConnectionState{}
		var captured context.Context
		ts.Server.withDashboardOrigin(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			captured = r.Context()
		})).ServeHTTP(httptest.NewRecorder(), req)
		cookie := ts.Server.cookieAttributes(captured)
		if !cookie.Secure || requestOrigin(captured) != "https://example.com" {
			t.Fatalf("expected Secure cookie and https origin for direct TLS, got cookie=%+v origin=%q", cookie, requestOrigin(captured))
		}
	})

	t.Run("missing X-Forwarded-Proto in proxy mode logs warning once and falls back to http", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := logging.New(logging.Config{Level: logging.LevelWarn, Format: logging.FormatJSON, Output: &logBuf})
		ts := newUnitServer(t, func(c *Config) {
			c.IsReverseProxied = true
			c.Logger = logger
		})
		ctx1 := ts.Server.withRequestOriginContext(http.MethodPost, "/api/v1/session/logout")
		ctx2 := ts.Server.withRequestOriginContext(http.MethodPost, "/api/v1/session/logout")
		if ts.Server.cookieAttributes(ctx1).Secure || ts.Server.cookieAttributes(ctx2).Secure {
			t.Fatal("expected non-Secure cookies when X-Forwarded-Proto is missing")
		}
		if count := strings.Count(logBuf.String(), "IS_REVERSE_PROXIED is enabled but X-Forwarded-Proto is missing"); count != 1 {
			t.Fatalf("expected missing X-Forwarded-Proto warning once, got %d in %s", count, logBuf.String())
		}
	})

	t.Run("malformed or repeated forwarded headers log warning and fail closed", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := logging.New(logging.Config{Level: logging.LevelWarn, Format: logging.FormatJSON, Output: &logBuf})
		ts := newUnitServer(t, func(c *Config) {
			c.IsReverseProxied = true
			c.Logger = logger
		})
		cases := []struct {
			name    string
			headers [][2]string
		}{
			{"unsupported proto", [][2]string{{"X-Forwarded-Proto", "ftp"}}},
			{"comma-chained proto", [][2]string{{"X-Forwarded-Proto", "https, http"}}},
			{"repeated proto", [][2]string{{"X-Forwarded-Proto", "https"}, {"X-Forwarded-Proto", "http"}}},
			{"comma-chained host", [][2]string{{"X-Forwarded-Host", "a.example.com, b.example.com"}}},
			{"repeated host", [][2]string{{"X-Forwarded-Host", "a.example.com"}, {"X-Forwarded-Host", "b.example.com"}}},
			{"invalid host", [][2]string{{"X-Forwarded-Host", "bad host"}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				opts := []requestOption{withHeader("Origin", "https://example.com")}
				for _, h := range tc.headers {
					opts = append(opts, withHeader(h[0], h[1]))
				}
				w := ts.do(http.MethodPost, "/api/v1/tickers", `{"name":"Build"}`, opts...)
				if w.Code != http.StatusForbidden {
					t.Fatalf("status = %d, want 403 fail-closed", w.Code)
				}
			})
		}
	})
}

func (s *Server) withRequestOriginContext(method, path string, opts ...requestOption) context.Context {
	req := httptest.NewRequest(method, path, nil)
	for _, opt := range opts {
		opt(req)
	}
	var captured context.Context
	s.withDashboardOrigin(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		captured = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), req)
	return captured
}

func TestExternalDashboardCORS(t *testing.T) {
	type check func(t *testing.T, h http.Header)
	allowsOrigin := func(t *testing.T, h http.Header) {
		t.Helper()
		if h.Get("Access-Control-Allow-Origin") != externalOrigin || h.Get("Access-Control-Allow-Credentials") != "true" {
			t.Errorf("missing credentialed CORS headers: %v", h)
		}
	}
	noCORS := func(t *testing.T, h http.Header) {
		t.Helper()
		if h.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("unexpected Allow-Origin %q", h.Get("Access-Control-Allow-Origin"))
		}
	}
	preflightAllowed := func(t *testing.T, h http.Header) {
		t.Helper()
		allowsOrigin(t, h)
		if !strings.Contains(h.Get("Access-Control-Allow-Methods"), "DELETE") || h.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" {
			t.Errorf("unexpected preflight allowances: %v", h)
		}
		vary := h.Values("Vary")
		for _, want := range []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"} {
			if !slices.Contains(vary, want) {
				t.Errorf("Vary %v is missing %s", vary, want)
			}
		}
	}

	for _, tc := range []struct {
		name    string
		method  string
		headers [][2]string
		want    int
		check   check
	}{
		{"matching origin read gets credentialed CORS", http.MethodGet, [][2]string{{"Origin", externalOrigin}}, http.StatusUnauthorized, allowsOrigin},
		{"matching origin write gets credentialed CORS", http.MethodPost, [][2]string{{"Origin", externalOrigin}}, http.StatusUnauthorized, allowsOrigin},
		{"embedded-host origin is forbidden for reads", http.MethodGet, [][2]string{{"Origin", embeddedOrigin}}, http.StatusForbidden, noCORS},
		{"foreign origin is forbidden for writes", http.MethodPost, [][2]string{{"Origin", "https://evil.test"}}, http.StatusForbidden, noCORS},
		// Ticker scripts and curl send no Origin; only browser requests carry one.
		{"requests without Origin are not CORS requests", http.MethodPost, nil, http.StatusUnauthorized, noCORS},
		{"valid preflight", http.MethodOptions, [][2]string{
			{"Origin", externalOrigin}, {"Access-Control-Request-Method", "POST"}, {"Access-Control-Request-Headers", "content-type, Authorization"},
		}, http.StatusNoContent, preflightAllowed},
		{"preflight with an unlisted header", http.MethodOptions, [][2]string{
			{"Origin", externalOrigin}, {"Access-Control-Request-Method", "POST"}, {"Access-Control-Request-Headers", "X-Custom"},
		}, http.StatusForbidden, noCORS},
		{"preflight with an unlisted method", http.MethodOptions, [][2]string{
			{"Origin", externalOrigin}, {"Access-Control-Request-Method", "TRACE"},
		}, http.StatusForbidden, noCORS},
		{"preflight with repeated methods", http.MethodOptions, [][2]string{
			{"Origin", externalOrigin}, {"Access-Control-Request-Method", "GET"}, {"Access-Control-Request-Method", "POST"},
		}, http.StatusForbidden, noCORS},
		{"preflight from a foreign origin", http.MethodOptions, [][2]string{
			{"Origin", "https://evil.test"}, {"Access-Control-Request-Method", "POST"},
		}, http.StatusForbidden, noCORS},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newUnitServer(t, func(c *Config) {
				c.AllowedOrigin = externalOrigin + "/"
				c.DisableEmbeddedDashboard = true
			})
			opts := make([]requestOption, 0, len(tc.headers))
			for _, h := range tc.headers {
				opts = append(opts, withHeader(h[0], h[1]))
			}
			body := ""
			if tc.method == http.MethodPost {
				body = `{"name":"Build"}`
			}
			w := ts.do(tc.method, "/api/v1/tickers", body, opts...)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if !slices.Contains(w.Header().Values("Vary"), "Origin") {
				t.Errorf("external mode must vary on Origin, got %v", w.Header().Values("Vary"))
			}
			tc.check(t, w.Header())
		})
	}
}

func TestNewRejectsInvalidExternalOrigin(t *testing.T) {
	ts := newUnitServer(t, nil)
	for _, origin := range []string{"https://dash.example.test/path", "ftp://dash.example.test", "https://user@dash.example.test"} {
		if _, err := New(Config{UseCases: ts.config.UseCases, Hub: ts.hub, AllowedOrigin: origin}); err == nil {
			t.Errorf("New accepted invalid external origin %q", origin)
		}
	}
	if _, err := New(Config{}); err == nil {
		t.Error("New accepted a configuration without use cases and hub")
	}
}

func TestSessionGuard(t *testing.T) {
	expiredButSigned := signSession(testSecret, testNow.Add(-time.Second), 1, "expired")
	wrongSecret := signSession("another-secret-of-sufficient-length-000", testNow.Add(time.Hour), 1, "forged")
	unregistered := signSession(testSecret, testNow.Add(time.Hour), 1, "unregistered")
	staleVersion := signSession(testSecret, testNow.Add(time.Hour), 0, "stale")

	for _, tc := range []struct {
		name   string
		cookie string
		setup  func(*testServer)
		want   int
	}{
		{"missing cookie", "", nil, http.StatusUnauthorized},
		{"malformed cookie", "not-base64!", nil, http.StatusUnauthorized},
		{"wrong signature", wrongSecret, func(ts *testServer) { ts.store.addSession(wrongSecret, 1) }, http.StatusUnauthorized},
		{"expired cookie", expiredButSigned, func(ts *testServer) { ts.store.addSession(expiredButSigned, 1) }, http.StatusUnauthorized},
		{"signed but not tracked", unregistered, nil, http.StatusUnauthorized},
		{"invalidated session version", staleVersion, func(ts *testServer) { ts.store.addSession(staleVersion, 1) }, http.StatusUnauthorized},
		{"store failure", "", func(ts *testServer) { ts.store.sessionErr = errors.New("disk I/O error") }, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newUnitServer(t, nil)
			cookie := tc.cookie
			if tc.setup != nil {
				tc.setup(ts)
			}
			if tc.name == "store failure" {
				cookie = ts.validSession("store-failure")
			}
			var opts []requestOption
			if cookie != "" {
				opts = append(opts, withCookie(cookie))
			}
			w := ts.do(http.MethodGet, "/api/v1/tickers", "", opts...)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if strings.Contains(w.Body.String(), "disk I/O") || !strings.Contains(w.Body.String(), "admin session required") {
				t.Fatalf("unexpected guard body: %s", w.Body)
			}
		})
	}

	t.Run("valid session", func(t *testing.T) {
		ts := newUnitServer(t, nil)
		w := ts.do(http.MethodGet, "/api/v1/tickers", "", withCookie(ts.validSession("valid")))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tickers":[]`) {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
	})
}

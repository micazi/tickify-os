package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestExternalDashboard(t *testing.T) {
	const origin = "https://dashboard.example.com"
	const apiURL = "https://api.example.com"
	s, err := newServer(Config{
		DataDir: t.TempDir(), AdminUser: "admin", AdminPassword: "test-password",
		SecretKey:                "test-secret-key-with-at-least-32-bytes",
		DisableEmbeddedDashboard: true, ExternalDashboardURL: "https://DASHBOARD.example.com:443/",
	}, fstest.MapFS{"logo.webp": {Data: []byte("light WebP")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for _, path := range []string{"/", "/assets/"} {
		if w := request(t, s, http.MethodGet, path, nil, nil, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, w.Code)
		}
	}
	for _, path := range []string{"/healthz", "/openapi.json", "/api/v1/appearance/logo/light"} {
		if w := request(t, s, http.MethodGet, path, nil, nil, ""); w.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", path, w.Code)
		}
	}

	call := func(method, path string, origins []string, cookie *http.Cookie, body string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, apiURL+path, strings.NewReader(body))
		for _, value := range origins {
			r.Header.Add("Origin", value)
		}
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	allowed := []string{origin}
	for _, tt := range []struct {
		method, path string
		origins      []string
		headers      map[string]string
		status       int
		cors         bool
	}{
		{http.MethodOptions, "/api/v1/session", allowed, map[string]string{"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "content-type"}, 204, true},
		{http.MethodOptions, "/api/v1/session", allowed, map[string]string{"Access-Control-Request-Method": "TRACE"}, 403, false},
		{http.MethodOptions, "/api/v1/session", allowed, map[string]string{"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "x-custom"}, 403, false},
		{http.MethodOptions, "/api/v1/session", []string{"https://other.example.com"}, map[string]string{"Access-Control-Request-Method": "POST"}, 403, false},
		{http.MethodGet, "/api/v1/stream", allowed, nil, 401, true},
		{http.MethodGet, "/api/v1/stream", []string{apiURL}, nil, 403, false},
		{http.MethodGet, "/api/v1/feed", []string{origin, origin}, nil, 403, false},
		{http.MethodPost, "/api/v1/session", []string{"null"}, nil, 403, false},
	} {
		w := call(tt.method, tt.path, tt.origins, nil, "", tt.headers)
		if w.Code != tt.status {
			t.Errorf("%s %s (%v) status = %d, want %d", tt.method, tt.path, tt.origins, w.Code, tt.status)
		}
		if tt.cors && (w.Header().Get("Access-Control-Allow-Origin") != origin || w.Header().Get("Access-Control-Allow-Credentials") != "true" || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Origin")) {
			t.Errorf("approved request lacks CORS headers: %v", w.Header())
		}
		if !tt.cors && w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("rejected request has CORS headers: %v", w.Header())
		}
		if tt.status == http.StatusNoContent && (!strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "POST") || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Content-Type")) {
			t.Errorf("preflight lacks method or headers: %v", w.Header())
		}
	}

	loginResponse := call(http.MethodPost, "/api/v1/session", allowed, nil, `{"username":"admin","password":"test-password"}`, map[string]string{"Content-Type": "application/json"})
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("external dashboard login status = %d: %s", loginResponse.Code, loginResponse.Body)
	}
	cookie := sessionCookieFrom(t, loginResponse)
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteNoneMode {
		t.Fatalf("external HTTPS session has unexpected cookie attributes: %v", cookie)
	}
	if w := call(http.MethodGet, "/api/v1/feed", allowed, cookie, "", nil); w.Code != http.StatusOK {
		t.Errorf("authenticated external dashboard feed status = %d", w.Code)
	}
	if w := call(http.MethodGet, "/api/v1/admin/system", allowed, cookie, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), apiURL) {
		t.Errorf("system status = %d, body = %s", w.Code, w.Body)
	}
	_, key := createTicker(t, s, cookie)
	if w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Native client"}, nil, key); w.Code != http.StatusCreated {
		t.Errorf("native Ticker status = %d: %s", w.Code, w.Body)
	}
	w := call(http.MethodPost, "/api/v1/session/logout", allowed, cookie, "", nil)
	cookies := w.Result().Cookies()
	if w.Code != http.StatusOK || len(cookies) != 1 || cookies[0].MaxAge != -1 || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteNoneMode {
		t.Errorf("logout status = %d, cookies = %v", w.Code, cookies)
	}
}

func TestEmbeddedDashboardWriteOrigin(t *testing.T) {
	s := newTestServer(t, t.TempDir())
	for _, tt := range []struct {
		origin string
		status int
	}{
		{"http://127.0.0.1:5173", http.StatusUnauthorized},
		{"http://127.0.0.1:8080", http.StatusForbidden},
		{"null", http.StatusForbidden},
	} {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/v1/tickers", strings.NewReader(`{"name":"test"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", tt.origin)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != tt.status || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("embedded request from %s status = %d, want %d, headers = %v", tt.origin, w.Code, tt.status, w.Header())
		}
	}
}

func TestExternalDashboardRequiresOrigin(t *testing.T) {
	s, err := New(Config{
		DataDir: t.TempDir(), AdminUser: "admin", AdminPassword: "test-password",
		SecretKey: "test-secret-key-with-at-least-32-bytes", DisableEmbeddedDashboard: true,
	})
	if err == nil {
		_ = s.Close()
		t.Fatal("New accepted disabled embedded dashboard without the external origin")
	}
}

func TestSecureExternalDashboardCookieAttributes(t *testing.T) {
	s := newTestServer(t, t.TempDir())
	_ = s
	r := httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	r.Header.Set("Content-Type", "application/json")
	extApp, err := New(Config{
		DataDir: t.TempDir(), AdminUser: "admin", AdminPassword: "test-password",
		SecretKey:        "test-secret-key-with-at-least-32-bytes",
		IsReverseProxied: true, DisableEmbeddedDashboard: true,
		ExternalDashboardURL: "http://127.0.0.1:5173",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer extApp.Close()
	r.Header.Set("Origin", "http://127.0.0.1:5173")
	r.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	extApp.Handler().ServeHTTP(w, r)
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "tickify_session" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.Secure || cookie.SameSite != http.SameSiteNoneMode {
		t.Errorf("secure API cookie for an HTTP external dashboard has attributes %v", cookie)
	}
}

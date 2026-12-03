package app

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/micazi/tickify-os/internal/core/config"
	"github.com/micazi/tickify-os/internal/core/logging"
)

func accountRequest(t *testing.T, s *Server, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	return request(t, s, method, path, body, cookie, "")
}

func sessionFor(t *testing.T, s *Server, password, code string) *httptest.ResponseRecorder {
	t.Helper()
	return accountRequest(t, s, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": password, "code": code}, nil)
}

func sessionCookieFrom(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "tickify_session" {
			return c
		}
	}
	t.Fatalf("no session cookie: status=%d body=%s", w.Code, w.Body.String())
	return nil
}

func testOTP(t *testing.T, secret string, when time.Time) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(when.Unix()/30))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(counter[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 15
	number := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", number%1000000)
}

func TestAdminBootstrapPasswordChangeAndSessionRevocation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	old := login(t, s)
	changed := accountRequest(t, s, http.MethodPut, "/api/v1/admin/account/password", map[string]string{"current_password": "test-password", "new_password": "a-new-long-password"}, old)
	if changed.Code != http.StatusOK {
		t.Fatalf("change: %d %s", changed.Code, changed.Body.String())
	}
	current := sessionCookieFrom(t, changed)
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, old); w.Code != 401 {
		t.Fatalf("old session still valid: %d", w.Code)
	}
	if w := sessionFor(t, s, "test-password", ""); w.Code != 401 {
		t.Fatalf("old password still valid: %d", w.Code)
	}
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, current); w.Code != 200 {
		t.Fatalf("new session invalid: %d", w.Code)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := newTestServer(t, dir)
	if w := sessionFor(t, restarted, "test-password", ""); w.Code != 401 {
		t.Fatalf("env password replaced account after restart: %d", w.Code)
	}
	if w := sessionFor(t, restarted, "a-new-long-password", ""); w.Code != 200 {
		t.Fatalf("changed password lost after restart: %d %s", w.Code, w.Body.String())
	}
}

func TestTOTPSetupQRLoginRecoveryAndDisable(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	if w := accountRequest(t, s, http.MethodPost, "/api/v1/admin/2fa/setup", map[string]string{"password": "wrong"}, cookie); w.Code != 401 {
		t.Fatalf("wrong setup password: %d", w.Code)
	}
	setup := accountRequest(t, s, http.MethodPost, "/api/v1/admin/2fa/setup", map[string]string{"password": "test-password"}, cookie)
	if setup.Code != 200 {
		t.Fatalf("setup: %d %s", setup.Code, setup.Body.String())
	}
	data := decode[struct {
		Secret string `json:"secret"`
		URI    string `json:"uri"`
	}](t, setup)
	parsed, err := url.Parse(data.URI)
	if err != nil || parsed.Scheme != "otpauth" || parsed.Host != "totp" || parsed.Query().Get("secret") != data.Secret || parsed.Query().Get("issuer") != "Tickify" {
		t.Fatalf("invalid QR URI: %q %v", data.URI, err)
	}
	code := testOTP(t, data.Secret, time.Now())
	confirm := accountRequest(t, s, http.MethodPost, "/api/v1/admin/2fa/confirm", map[string]string{"code": code}, cookie)
	if confirm.Code != 200 {
		t.Fatalf("confirm: %d %s", confirm.Code, confirm.Body.String())
	}
	result := decode[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, confirm)
	if len(result.RecoveryCodes) != 10 {
		t.Fatalf("recovery codes=%d", len(result.RecoveryCodes))
	}
	renewed := sessionCookieFrom(t, confirm)
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/admin/account", nil, renewed); w.Code != 200 {
		t.Fatalf("renewed session after enabling 2FA: %d", w.Code)
	}
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, cookie); w.Code != 401 {
		t.Fatalf("session not revoked after enabling 2FA: %d", w.Code)
	}
	challenge := sessionFor(t, s, "test-password", "")
	if challenge.Code != 202 || len(challenge.Result().Cookies()) != 0 {
		t.Fatalf("challenge: %d %s", challenge.Code, challenge.Body.String())
	}
	if w := sessionFor(t, s, "test-password", "000000"); w.Code != 401 {
		t.Fatalf("invalid OTP: %d", w.Code)
	}
	if w := sessionFor(t, s, "test-password", result.RecoveryCodes[0]); w.Code != 200 {
		t.Fatalf("recovery login: %d %s", w.Code, w.Body.String())
	}
	if w := sessionFor(t, s, "test-password", result.RecoveryCodes[0]); w.Code != 401 {
		t.Fatalf("recovery reused: %d", w.Code)
	}
	second := sessionFor(t, s, "test-password", testOTP(t, data.Secret, time.Now()))
	if second.Code != 200 {
		t.Fatalf("OTP login: %d %s", second.Code, second.Body.String())
	}
	current := sessionCookieFrom(t, second)
	disabled := accountRequest(t, s, http.MethodDelete, "/api/v1/admin/2fa", map[string]string{"password": "test-password", "code": result.RecoveryCodes[1]}, current)
	if disabled.Code != 200 {
		t.Fatalf("disable: %d %s", disabled.Code, disabled.Body.String())
	}
	if w := sessionFor(t, s, "test-password", ""); w.Code != 200 {
		t.Fatalf("password login after disable: %d", w.Code)
	}
}

func TestAdminPreferencesAndReadOnlyURL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := New(Config{DataDir: dir, AdminUser: "admin", AdminPassword: "test-password", SecretKey: "test-secret-key-with-at-least-32-bytes"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/admin/system", nil, nil); w.Code != 401 {
		t.Fatalf("unauthorized system: %d", w.Code)
	}
	cookie := login(t, s)
	system := accountRequest(t, s, http.MethodGet, "https://tickify.example.com/api/v1/admin/system", nil, cookie)
	if system.Code != 200 || !strings.Contains(system.Body.String(), "https://tickify.example.com") {
		t.Fatalf("system: %d %s", system.Code, system.Body.String())
	}
	var sysPayload struct {
		PublicURL string `json:"public_url"`
		Version   string `json:"version"`
	}
	if err := json.Unmarshal(system.Body.Bytes(), &sysPayload); err != nil {
		t.Fatalf("decode system payload: %v", err)
	}
	if sysPayload.PublicURL != "https://tickify.example.com" || sysPayload.Version != config.Version() {
		t.Fatalf("system payload = %+v, want version %q", sysPayload, config.Version())
	}
	update := accountRequest(t, s, http.MethodPut, "/api/v1/admin/preferences", map[string]string{"language": "es", "theme_mode": "system", "time_zone": "Africa/Cairo"}, cookie)
	if update.Code != 200 {
		t.Fatalf("preferences: %d %s", update.Code, update.Body.String())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(Config{DataDir: dir, AdminUser: "admin", AdminPassword: "test-password", SecretKey: "test-secret-key-with-at-least-32-bytes"})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	saved := accountRequest(t, restarted, http.MethodGet, "/api/v1/admin/account", nil, cookie)
	if saved.Code != 200 || !strings.Contains(saved.Body.String(), `"language":"es"`) || !strings.Contains(saved.Body.String(), `"theme_mode":"system"`) {
		t.Fatalf("saved preferences: %d %s", saved.Code, saved.Body.String())
	}
	italian := accountRequest(t, restarted, http.MethodPut, "/api/v1/admin/preferences", map[string]string{"language": "it", "theme_mode": "dark", "time_zone": "Africa/Cairo"}, cookie)
	if italian.Code != 200 || !strings.Contains(italian.Body.String(), `"language":"it"`) {
		t.Fatalf("Italian preferences: %d %s", italian.Code, italian.Body.String())
	}
	german := accountRequest(t, restarted, http.MethodPut, "/api/v1/admin/preferences", map[string]string{"language": "de", "theme_mode": "dark", "time_zone": "Africa/Cairo"}, cookie)
	if german.Code != 200 || !strings.Contains(german.Body.String(), `"language":"de"`) {
		t.Fatalf("German preferences: %d %s", german.Code, german.Body.String())
	}
	unsupported := accountRequest(t, restarted, http.MethodPut, "/api/v1/admin/preferences", map[string]string{"language": "ar", "theme_mode": "dark", "time_zone": "Africa/Cairo"}, cookie)
	if unsupported.Code != 400 {
		t.Fatalf("Arabic preference should be unsupported: %d %s", unsupported.Code, unsupported.Body.String())
	}
	for _, badZone := range []string{"", "   ", "Invalid/Zone"} {
		bad := accountRequest(t, restarted, http.MethodPut, "/api/v1/admin/preferences", map[string]string{"language": "it", "theme_mode": "dark", "time_zone": badZone}, cookie)
		if bad.Code != 400 {
			t.Fatalf("timezone %q should be rejected with 400, got %d %s", badZone, bad.Code, bad.Body.String())
		}
	}
	stillSaved := accountRequest(t, restarted, http.MethodGet, "/api/v1/admin/account", nil, cookie)
	if stillSaved.Code != 200 || !strings.Contains(stillSaved.Body.String(), `"time_zone":"Africa/Cairo"`) {
		t.Fatalf("saved timezone should remain Africa/Cairo: %d %s", stillSaved.Code, stillSaved.Body.String())
	}
}

func TestAppearanceColorsAndValidatedLogo(t *testing.T) {
	const lightDefault = "light WebP"
	const darkDefault = "dark WebP"
	s := newServerWithLogoFiles(t, fstest.MapFS{
		"logo.webp":      {Data: []byte(lightDefault)},
		"logo-dark.webp": {Data: []byte(darkDefault)},
	})
	checkDefault := func(mode, expected string) {
		t.Helper()
		w := accountRequest(t, s, http.MethodGet, "/api/v1/appearance/logo/"+mode, nil, nil)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/webp" || w.Body.String() != expected {
			t.Fatalf("%s default: status=%d type=%q body=%q", mode, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s default: unexpected headers %v", mode, w.Header())
		}
	}
	checkDefault("light", lightDefault)
	checkDefault("dark", darkDefault)
	cookie := login(t, s)
	changed := accountRequest(t, s, http.MethodPut, "/api/v1/admin/appearance/colors", map[string]string{"light_primary": "#175A8D", "dark_primary": "#8AD3F2"}, cookie)
	if changed.Code != 200 {
		t.Fatalf("colors: %d %s", changed.Code, changed.Body.String())
	}
	if w := accountRequest(t, s, http.MethodPut, "/api/v1/admin/appearance/colors", map[string]string{"light_primary": "not-color", "dark_primary": "#8AD3F2"}, cookie); w.Code != 400 {
		t.Fatalf("invalid color: %d", w.Code)
	}
	public := accountRequest(t, s, http.MethodGet, "/api/v1/appearance", nil, nil)
	if public.Code != 200 || !strings.Contains(public.Body.String(), "#175A8D") {
		t.Fatalf("public appearance: %d %s", public.Code, public.Body.String())
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	upload := accountRequest(t, s, http.MethodPut, "/api/v1/admin/appearance/logo/light", map[string]string{"mime_type": "image/png", "data": base64.StdEncoding.EncodeToString(encoded.Bytes())}, cookie)
	if upload.Code != 200 {
		t.Fatalf("upload: %d %s", upload.Code, upload.Body.String())
	}
	logo := accountRequest(t, s, http.MethodGet, "/api/v1/appearance/logo/light", nil, nil)
	if logo.Code != 200 || logo.Header().Get("Content-Type") != "image/png" || !bytes.Equal(logo.Body.Bytes(), encoded.Bytes()) {
		t.Fatalf("logo: %d %s", logo.Code, logo.Header().Get("Content-Type"))
	}
	checkDefault("dark", darkDefault)
	if w := accountRequest(t, s, http.MethodPut, "/api/v1/admin/appearance/logo/light", map[string]string{"mime_type": "image/png", "data": base64.StdEncoding.EncodeToString([]byte("<script>bad</script>"))}, cookie); w.Code != 400 {
		t.Fatalf("invalid image: %d", w.Code)
	}
	reset := accountRequest(t, s, http.MethodDelete, "/api/v1/admin/appearance/logo/light", nil, cookie)
	if reset.Code != 200 {
		t.Fatalf("reset: %d %s", reset.Code, reset.Body.String())
	}
	checkDefault("light", lightDefault)
	checkDefault("dark", darkDefault)
}

func newServerWithLogoFiles(t *testing.T, files fstest.MapFS) *Server {
	t.Helper()
	s, err := newServer(Config{
		DataDir: t.TempDir(), AdminUser: "admin", AdminPassword: "test-password",
		SecretKey: "test-secret-key-with-at-least-32-bytes",
	}, files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestMissingDefaultLogos(t *testing.T) {
	s := newServerWithLogoFiles(t, fstest.MapFS{"index.html": {Data: []byte("Tickify")}})
	for _, mode := range []string{"light", "dark", "invalid"} {
		w := accountRequest(t, s, http.MethodGet, "/api/v1/appearance/logo/"+mode, nil, nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("logo %s: status=%d, want 404", mode, w.Code)
		}
	}
	if w := accountRequest(t, s, http.MethodGet, "/", nil, nil); w.Code != http.StatusOK {
		t.Fatalf("dashboard status=%d with missing logos", w.Code)
	}
}

func TestAdminLoginRateLimitAndOriginProtection(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	for i := 0; i < 5; i++ {
		w := sessionFor(t, s, "wrong", "")
		if w.Code != 401 {
			t.Fatalf("attempt %d: %d", i, w.Code)
		}
	}
	if w := sessionFor(t, s, "test-password", ""); w.Code != 429 {
		t.Fatalf("correct password should be temporarily rate limited: %d", w.Code)
	}
	origin := httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	origin.Header.Set("Content-Type", "application/json")
	origin.Header.Set("Origin", "https://another.example")
	result := httptest.NewRecorder()
	s.Handler().ServeHTTP(result, origin)
	if result.Code != 403 {
		t.Fatalf("cross-origin write: %d", result.Code)
	}
}

func TestAdminLoginRateLimitDisabledAllowsUnlimitedAttempts(t *testing.T) {
	var logBuf bytes.Buffer
	logger := logging.New(logging.Config{Level: logging.LevelInfo, Format: logging.FormatJSON, Output: &logBuf})
	s, err := New(Config{
		DataDir:                    filepath.Join(t.TempDir(), "data"),
		AdminUser:                  "admin",
		AdminPassword:              "test-password",
		SecretKey:                  "test-secret-key-with-at-least-32-bytes",
		DisableAdminLoginRateLimit: true,
		Logger:                     logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	if !strings.Contains(logBuf.String(), `"admin_login_rate_limit":false`) {
		t.Fatalf("expected admin_login_rate_limit=false in startup logs, got %s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), "admin login rate limiting disabled") {
		t.Fatalf("expected admin login rate limiting disabled warning in startup logs, got %s", logBuf.String())
	}

	for i := 0; i < 6; i++ {
		w := sessionFor(t, s, "wrong", "")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status=%d, want 401", i, w.Code)
		}
	}
	w := sessionFor(t, s, "test-password", "")
	if w.Code != http.StatusOK {
		t.Fatalf("valid login after failed attempts: status=%d body=%s", w.Code, w.Body.String())
	}
	sessionCookieFrom(t, w)
}

func TestOperatorResetClearsSecondFactorAndSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	cookie := login(t, s)
	changed := accountRequest(t, s, http.MethodPut, "/api/v1/admin/account/password", map[string]string{"current_password": "test-password", "new_password": "changed-long-password"}, cookie)
	if changed.Code != 200 {
		t.Fatalf("change: %d %s", changed.Code, changed.Body.String())
	}
	current := sessionCookieFrom(t, changed)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ResetAdminSecurity(dir, "test-password"); err != nil {
		t.Fatal(err)
	}
	restarted := newTestServer(t, dir)
	if w := accountRequest(t, restarted, http.MethodGet, "/api/v1/feed", nil, current); w.Code != 401 {
		t.Fatalf("old session after reset: %d", w.Code)
	}
	if w := sessionFor(t, restarted, "changed-long-password", ""); w.Code != 401 {
		t.Fatalf("changed password after reset: %d", w.Code)
	}
	if w := sessionFor(t, restarted, "test-password", ""); w.Code != 200 {
		t.Fatalf("bootstrap password after reset: %d %s", w.Code, w.Body.String())
	}
}

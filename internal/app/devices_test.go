package app

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/core/config"
)

const testDeviceAdminPassword = "test-password"

func createDevicePairing(t *testing.T, s *Server, cookie *http.Cookie, password string) (string, string) {
	t.Helper()
	w := request(t, s, http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{"password": password}, cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create pairing status=%d: %s", w.Code, w.Body.String())
	}
	var res struct {
		ID               string `json:"id"`
		Code             string `json:"code"`
		ExpiresInSeconds int64  `json:"expires_in_seconds"`
		ServerURL        string `json:"server_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.ID == "" || res.Code == "" || res.ExpiresInSeconds != 300 || res.ServerURL == "" {
		t.Fatalf("unexpected pairing response: %+v", res)
	}
	sysResp := request(t, s, http.MethodGet, "/api/v1/admin/system", nil, cookie, "")
	if sysResp.Code != http.StatusOK || !strings.Contains(sysResp.Body.String(), res.ServerURL) {
		t.Fatalf("system public_url mismatch: sys=%s pairing_server_url=%s", sysResp.Body.String(), res.ServerURL)
	}
	return res.ID, res.Code
}

func TestConnectedDevicesPairingAuthAndLifecycle(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dataDir)
	cookie := login(t, s)

	// 1. Password confirmation gate.
	w := request(t, s, http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{"password": "wrong"}, cookie, "")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "current password is incorrect") {
		t.Fatalf("wrong password status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{"password": testDeviceAdminPassword}, nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated pairing creation status=%d", w.Code)
	}

	// 2. Create pairing, poll pending, exchange code, poll paired.
	pairingID, code := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	w = request(t, s, http.MethodGet, "/api/v1/admin/devices/pairings/"+pairingID, nil, cookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pending"`) {
		t.Fatalf("pending status=%d body=%s", w.Code, w.Body.String())
	}

	pairResp := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code":             strings.ToLower(code),
		"device_name":      "system",
		"platform":         "ios",
		"platform_version": "27.2",
		"app_version":      "1.0.0",
	}, nil, "")
	if pairResp.Code != http.StatusCreated {
		t.Fatalf("pair status=%d body=%s", pairResp.Code, pairResp.Body.String())
	}
	var paired struct {
		Device struct {
			ID              string `json:"id"`
			Name            string `json:"name"`
			Platform        string `json:"platform"`
			PlatformVersion string `json:"platform_version"`
			TokenPrefix     string `json:"token_prefix"`
		} `json:"device"`
		Token  string `json:"token"`
		Server struct {
			TimeZone string `json:"time_zone"`
			Title    string `json:"title"`
			Version  string `json:"version"`
		} `json:"server"`
	}
	if err := json.Unmarshal(pairResp.Body.Bytes(), &paired); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(paired.Token, "tkd_") || paired.Device.ID == "" || paired.Device.Platform != "ios" || paired.Device.PlatformVersion != "27.2" || paired.Server.TimeZone == "" || paired.Server.Version != config.Version() {
		t.Fatalf("unexpected pair payload: %+v", paired)
	}

	// Replay returns uniform 401.
	if w := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": code}, nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("replay status=%d", w.Code)
	}

	// Poll confirms paired; cancel on consumed returns 409; unknown returns 404.
	w = request(t, s, http.MethodGet, "/api/v1/admin/devices/pairings/"+pairingID, nil, cookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"paired"`) || !strings.Contains(w.Body.String(), paired.Device.ID) {
		t.Fatalf("paired poll status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodDelete, "/api/v1/admin/devices/pairings/"+pairingID, nil, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("cancel consumed status=%d", w.Code)
	}
	if w := request(t, s, http.MethodGet, "/api/v1/admin/devices/pairings/missing", nil, cookie, ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Pairing not found") {
		t.Fatalf("missing pairing status=%d body=%s", w.Code, w.Body.String())
	}

	// 3. Least-privilege device token access & fail-closed precedence.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/feed", nil},
		{http.MethodGet, "/api/v1/tickers", nil},
		{http.MethodGet, "/api/v1/topics", nil},
		{http.MethodGet, "/api/v1/devices/me", nil},
	} {
		if w := request(t, s, tc.method, tc.path, tc.body, nil, paired.Token); w.Code != http.StatusOK {
			t.Fatalf("%s %s with device token status=%d body=%s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// Fail-closed: bad Authorization header with valid session cookie must return 401.
	if w := request(t, s, http.MethodGet, "/api/v1/feed", nil, cookie, "tkd_invalid"); w.Code != http.StatusUnauthorized {
		t.Fatalf("bad bearer + valid cookie status=%d, want 401", w.Code)
	}
	// Session cookie rejected on /devices/me.
	if w := request(t, s, http.MethodGet, "/api/v1/devices/me", nil, cookie, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("/devices/me with cookie status=%d, want 401", w.Code)
	}

	// Admin & mutation routes reject device token.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v1/admin/account", nil},
		{http.MethodGet, "/api/v1/admin/devices", nil},
		{http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{"password": testDeviceAdminPassword}},
		{http.MethodPost, "/api/v1/tickers", map[string]string{"name": "Blocked"}},
		{http.MethodPost, "/api/v1/topics", map[string]string{"name": "blocked"}},
		{http.MethodPost, "/api/v1/notify", map[string]string{"title": "Blocked"}},
	} {
		if w := request(t, s, tc.method, tc.path, tc.body, nil, paired.Token); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s with device token status=%d, want 401", tc.method, tc.path, w.Code)
		}
	}

	// 4. Decision response from device records non-spoofable "<username> (<device_name>)".
	_, tickerKey := createTicker(t, s, cookie)
	decResp := request(t, s, http.MethodPost, "/api/v1/decide", map[string]any{
		"request_id":  "dev-dec-1",
		"title":       "Deploy?",
		"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
		"deadline_at": stamp(time.Now().Add(time.Hour)),
	}, nil, tickerKey)
	if decResp.Code != http.StatusCreated {
		t.Fatalf("create decision status=%d body=%s", decResp.Code, decResp.Body.String())
	}
	var dec Tick
	if err := json.Unmarshal(decResp.Body.Bytes(), &dec); err != nil {
		t.Fatal(err)
	}
	respondResp := request(t, s, http.MethodPost, "/api/v1/decisions/"+dec.ID+"/respond", map[string]string{"option_id": "yes"}, nil, paired.Token)
	if respondResp.Code != http.StatusOK {
		t.Fatalf("device respond status=%d body=%s", respondResp.Code, respondResp.Body.String())
	}
	var resolved Tick
	if err := json.Unmarshal(respondResp.Body.Bytes(), &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.Decision == nil || resolved.Decision.ResolvedBy == nil || *resolved.Decision.ResolvedBy != "admin (system)" {
		t.Fatalf("resolved_by = %v, want admin (system)", resolved.Decision)
	}

	// 5. Rename, list, and revoke device.
	w = request(t, s, http.MethodPatch, "/api/v1/admin/devices/"+paired.Device.ID, map[string]string{"name": "Work iPhone"}, cookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Work iPhone") {
		t.Fatalf("rename status=%d body=%s", w.Code, w.Body.String())
	}

	// Password change cancels pending pairings while keeping active connected devices alive.
	pendingID, pendingCode := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	pwResp := request(t, s, http.MethodPut, "/api/v1/admin/account/password", map[string]string{
		"current_password": testDeviceAdminPassword,
		"new_password":     "new-strong-password-123",
	}, cookie, "")
	if pwResp.Code != http.StatusOK {
		t.Fatalf("password change status=%d body=%s", pwResp.Code, pwResp.Body.String())
	}
	cookie = pwResp.Result().Cookies()[0]
	if w := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": pendingCode}, nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("pending pairing survived password change: status=%d", w.Code)
	}
	if w := request(t, s, http.MethodGet, "/api/v1/admin/devices/pairings/"+pendingID, nil, cookie, ""); w.Code != http.StatusNotFound {
		t.Fatalf("pending pairing row survived password change: status=%d", w.Code)
	}
	if w := request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token); w.Code != http.StatusOK {
		t.Fatalf("active device was unexpectedly revoked on password change: status=%d", w.Code)
	}

	// Self-disconnect revokes device token.
	if w := request(t, s, http.MethodDelete, "/api/v1/devices/me", nil, nil, paired.Token); w.Code != http.StatusNoContent {
		t.Fatalf("self-disconnect status=%d", w.Code)
	}
	if w := request(t, s, http.MethodGet, "/api/v1/feed", nil, nil, paired.Token); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked device still accepted: status=%d", w.Code)
	}

	// 6. SSE with Bearer tkd_ terminates promptly on device revocation, and admin reset wipes all devices.
	_, sseCode := createDevicePairing(t, s, cookie, "new-strong-password-123")
	ssePair := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": sseCode, "device_name": "Pixel"}, nil, "")
	if ssePair.Code != http.StatusCreated {
		t.Fatalf("sse pair status=%d", ssePair.Code)
	}
	var ssePaired struct {
		Device struct {
			ID string `json:"id"`
		} `json:"device"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(ssePair.Body.Bytes(), &ssePaired); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	sseReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Authorization", "Bearer "+ssePaired.Token)
	sseResp, err := ts.Client().Do(sseReq)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("sse status=%d", sseResp.StatusCode)
	}

	if w := request(t, s, http.MethodDelete, "/api/v1/admin/devices/"+ssePaired.Device.ID, nil, cookie, ""); w.Code != http.StatusNoContent {
		t.Fatalf("revoke device status=%d", w.Code)
	}
	// Trigger an event so streamHandler's per-event ValidateDeviceToken closes the stream immediately.
	if w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Wake SSE"}, nil, tickerKey); w.Code != http.StatusCreated {
		t.Fatalf("notify status=%d", w.Code)
	}
	scanner := bufio.NewScanner(sseResp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		t.Fatalf("expected SSE stream to close without delivering post-revocation event, got %q", line)
	}

	// ResetAdminSecurity wipes remaining devices & pairings.
	_, code3 := createDevicePairing(t, s, cookie, "new-strong-password-123")
	pair3 := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": code3, "device_name": "iPad"}, nil, "")
	if pair3.Code != http.StatusCreated {
		t.Fatalf("pair3 status=%d", pair3.Code)
	}
	var p3 struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(pair3.Body.Bytes(), &p3)
	_ = s.Close()
	if err := ResetAdminSecurity(dataDir, testDeviceAdminPassword); err != nil {
		t.Fatalf("ResetAdminSecurity: %v", err)
	}
	s2 := newTestServer(t, dataDir)
	if w := request(t, s2, http.MethodGet, "/api/v1/feed", nil, nil, p3.Token); w.Code != http.StatusUnauthorized {
		t.Fatalf("device survived admin reset: status=%d", w.Code)
	}
}

func TestServerTitleExposedOnPairingAndAppearance(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := New(Config{
		DataDir:       dir,
		AdminUser:     "admin",
		AdminPassword: testDeviceAdminPassword,
		SecretKey:     "test-secret-key-with-at-least-32-bytes",
		ServerTitle:   "Home Lab",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	appResp := request(t, s, http.MethodGet, "/api/v1/appearance", nil, nil, "")
	if appResp.Code != http.StatusOK || !strings.Contains(appResp.Body.String(), `"server_title":"Home Lab"`) {
		t.Fatalf("appearance = %d %s", appResp.Code, appResp.Body.String())
	}

	cookie := login(t, s)
	createResp := request(t, s, http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{
		"password": testDeviceAdminPassword,
	}, cookie, "")
	if createResp.Code != http.StatusCreated || !strings.Contains(createResp.Body.String(), `"server_title":"Home Lab"`) {
		t.Fatalf("create pairing = %d %s", createResp.Code, createResp.Body.String())
	}
	var created struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(createResp.Body.Bytes(), &created)

	pairResp := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code":             created.Code,
		"device_name":      "Pixel 9",
		"platform":         "android",
		"platform_version": "15",
		"app_version":      "1.2.3",
	}, nil, "")
	if pairResp.Code != http.StatusCreated || !strings.Contains(pairResp.Body.String(), `"title":"Home Lab"`) || !strings.Contains(pairResp.Body.String(), `"platform_version":"15"`) {
		t.Fatalf("pair = %d %s", pairResp.Code, pairResp.Body.String())
	}
	var paired struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(pairResp.Body.Bytes(), &paired)

	meResp := request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token)
	if meResp.Code != http.StatusOK || !strings.Contains(meResp.Body.String(), `"title":"Home Lab"`) || !strings.Contains(meResp.Body.String(), `"platform_version":"15"`) || !strings.Contains(meResp.Body.String(), `"version":"`+config.Version()+`"`) {
		t.Fatalf("me = %d %s", meResp.Code, meResp.Body.String())
	}

	// Invalid platform_version is rejected with 400.
	_, code2 := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	badPair := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code":             code2,
		"platform":         "android",
		"platform_version": strings.Repeat("9", 65),
	}, nil, "")
	if badPair.Code != http.StatusBadRequest {
		t.Fatalf("overlong platform_version status=%d body=%s", badPair.Code, badPair.Body.String())
	}
}

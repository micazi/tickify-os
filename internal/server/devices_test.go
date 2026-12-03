package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func TestClientAuthPrecedenceAndDeviceEndpoints(t *testing.T) {
	ts := newUnitServer(t, nil)
	cookie := ts.validSession("dev-unit")
	devToken := "tkd_unit_device_token_1234567890"
	ts.store.addDevice(devToken, entities.ConnectedDevice{
		ID:           "dev-1",
		Name:         "Unit iPhone",
		Platform:     entities.DevicePlatformIOS,
		TokenPrefix:  devToken[:12],
		LastSeenUnix: testNow.Unix(),
	})

	// Valid device token accesses shared read routes and /devices/me.
	for _, path := range []string{"/api/v1/tickers", "/api/v1/topics", "/api/v1/devices/me"} {
		w := ts.do(http.MethodGet, path, "", withHeader("Authorization", "Bearer "+devToken))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s with device token status=%d body=%s", path, w.Code, w.Body.String())
		}
	}

	// Fail-closed: bad Authorization header with valid session cookie must return 401.
	for _, header := range []string{"Bearer bad", "Bearer tk_live_abc", "Basic abc"} {
		w := ts.do(http.MethodGet, "/api/v1/tickers", "", withCookie(cookie), withHeader("Authorization", header))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/tickers with %q + cookie status=%d, want 401", header, w.Code)
		}
	}

	// Session cookie cannot access /devices/me.
	if w := ts.do(http.MethodGet, "/api/v1/devices/me", "", withCookie(cookie)); w.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/devices/me with cookie status=%d, want 401", w.Code)
	}
	if w := ts.do(http.MethodDelete, "/api/v1/devices/me", "", withCookie(cookie)); w.Code != http.StatusUnauthorized {
		t.Fatalf("DELETE /api/v1/devices/me with cookie status=%d, want 401", w.Code)
	}

	// Device token cannot access admin device endpoints.
	if w := ts.do(http.MethodGet, "/api/v1/admin/devices", "", withHeader("Authorization", "Bearer "+devToken)); w.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/admin/devices with device token status=%d, want 401", w.Code)
	}

	// Stream rejects invalid or Ticker Bearer tokens.
	for _, header := range []string{"Bearer bad", "Bearer tk_live_abc"} {
		w := ts.do(http.MethodGet, "/api/v1/stream", "", withCookie(cookie), withHeader("Authorization", header))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET /api/v1/stream with %q status=%d, want 401", header, w.Code)
		}
	}

	// Explicit 404 messages & 409 on consumed pairing cancel.
	if w := ts.do(http.MethodDelete, "/api/v1/admin/devices/missing", "", withCookie(cookie)); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Device not found") {
		t.Fatalf("DELETE missing device status=%d body=%s", w.Code, w.Body.String())
	}
	if w := ts.do(http.MethodGet, "/api/v1/admin/devices/pairings/missing", "", withCookie(cookie)); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Pairing not found") {
		t.Fatalf("GET missing pairing status=%d body=%s", w.Code, w.Body.String())
	}

	consumedAt := testNow.Unix()
	ts.store.mu.Lock()
	ts.store.pairings["pair-consumed"] = entities.DevicePairing{ID: "pair-consumed", ConsumedAt: &consumedAt}
	ts.store.mu.Unlock()
	if w := ts.do(http.MethodDelete, "/api/v1/admin/devices/pairings/pair-consumed", "", withCookie(cookie)); w.Code != http.StatusConflict {
		t.Fatalf("DELETE consumed pairing status=%d body=%s", w.Code, w.Body.String())
	}
}

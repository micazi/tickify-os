package app

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

type fakeRelay struct {
	mu        sync.Mutex
	key       string
	platforms []string
	pushes    []map[string]any
	rawBodies []string
	srv       *httptest.Server
}

func newFakeRelay(t *testing.T, key string, platforms ...string) *fakeRelay {
	t.Helper()
	f := &fakeRelay{key: key, platforms: platforms}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRelay) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_key"}`)
		return
	}
	if r.Header.Get("Tickify-Instance") == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v1/ping":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "key": map[string]any{"id": "k1", "name": "Test key"},
			"platforms": f.platforms,
			"plan":      map[string]any{"name": "free", "monthly_cap": 500, "used_this_month": 3, "resets_at": "2099-01-01T00:00:00Z"},
			"limits":    map[string]any{"per_minute": 10},
		})
	case "/v1/push":
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.mu.Lock()
		f.pushes = append(f.pushes, body)
		f.rawBodies = append(f.rawBodies, string(raw))
		used := 100 + len(f.pushes)
		f.mu.Unlock()
		targets, _ := body["targets"].([]any)
		results := make([]map[string]any, len(targets))
		for i := range targets {
			results[i] = map[string]any{"index": i, "status": "sent"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results,
			"plan": map[string]any{"name": "free", "monthly_cap": 500, "used_this_month": used, "resets_at": "2099-01-01T00:00:00Z"}})
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeRelay) waitPushes(t *testing.T, n int) ([]map[string]any, []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		if len(f.pushes) >= n {
			p, r := append([]map[string]any(nil), f.pushes...), append([]string(nil), f.rawBodies...)
			f.mu.Unlock()
			return p, r
		}
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("relay got fewer than %d pushes", n)
	return nil, nil
}

// openSealedV1 is an independent sealed-v1 opener (docs/API.md, "Push relay"), so the
// test does not trust the server's own sealing code.
func openSealedV1(t *testing.T, sealed string, priv *ecdh.PrivateKey, deviceID string, signPub ed25519.PublicKey) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) < 1+32+12+16+64 || raw[0] != 1 {
		t.Fatalf("bad envelope: %v", err)
	}
	body, sig := raw[:len(raw)-64], raw[len(raw)-64:]
	aad := []byte("tickify-sealed-v1:" + deviceID)
	if !ed25519.Verify(signPub, append(append([]byte{}, body...), aad...), sig) {
		t.Fatal("signature does not verify with the pinned server key")
	}
	ephPub, nonce := body[1:33], body[33:45]
	peer, err := ecdh.X25519().NewPublicKey(ephPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := priv.ECDH(peer)
	if err != nil {
		t.Fatal(err)
	}
	salt := append(append([]byte{}, ephPub...), priv.PublicKey().Bytes()...)
	key, err := hkdf.Key(sha256.New, shared, salt, "tickify-sealed-v1", 32)
	if err != nil {
		t.Fatal(err)
	}
	aead, _ := chacha20poly1305.New(key)
	plain, err := aead.Open(nil, nonce, body[45:], aad)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	return plain
}

func TestPushRelayEndToEndSealed(t *testing.T) {
	const relayKey = "tkr_test_abcdefghijklmnop"
	relay := newFakeRelay(t, relayKey, "android")
	s, err := New(Config{
		DataDir:       filepath.Join(t.TempDir(), "data"),
		AdminUser:     "admin",
		AdminPassword: "test-password",
		SecretKey:     "test-secret-key-with-at-least-32-bytes",
		PushRelayURL:  relay.srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cookie := login(t, s)

	// Not set up yet.
	w := request(t, s, http.MethodGet, "/api/v1/admin/push-relay", nil, cookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodGet, "/api/v1/admin/push-relay", nil, nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated relay status=%d", w.Code)
	}

	// Pair an encrypting Android device and a legacy device.
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, code := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	w = request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code": code, "device_name": "Pixel", "platform": "android",
		"enc_public_key": base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
	}, nil, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("pair status=%d body=%s", w.Code, w.Body.String())
	}
	var paired struct {
		Device struct {
			ID        string `json:"id"`
			Encrypted bool   `json:"encrypted"`
			Push      string `json:"push"`
		} `json:"device"`
		Token  string `json:"token"`
		Server struct {
			SignPublicKey string `json:"sign_public_key"`
			E2EE          string `json:"e2ee"`
		} `json:"server"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &paired); err != nil {
		t.Fatal(err)
	}
	if !paired.Device.Encrypted || paired.Device.Push != "no_token" || paired.Server.E2EE != "sealed-v1" || paired.Server.SignPublicKey == "" {
		t.Fatalf("pair response=%s", w.Body.String())
	}
	signPub, err := base64.RawURLEncoding.DecodeString(paired.Server.SignPublicKey)
	if err != nil || len(signPub) != ed25519.PublicKeySize {
		t.Fatalf("sign key: %v", err)
	}
	me := request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token)
	if !strings.Contains(me.Body.String(), paired.Server.SignPublicKey) {
		t.Fatalf("devices/me lacks the pinned key: %s", me.Body.String())
	}
	if relayInfo := devicePushRelay(t, me.Body.Bytes()); relayInfo.Configured || relayInfo.Status != "" {
		t.Fatalf("devices/me relay before a key: %s", me.Body.String())
	}
	_, legacyCode := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	w = request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": legacyCode, "platform": "android"}, nil, "")
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "sign_public_key") || !strings.Contains(w.Body.String(), `"push":"no_key"`) {
		t.Fatalf("legacy pair status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": "x", "enc_public_key": "short"}, nil, ""); w.Code < 400 {
		t.Fatalf("bad enc key accepted: %d", w.Code)
	}

	// Register the push token.
	w = request(t, s, http.MethodPut, "/api/v1/devices/me/push", map[string]string{"env": "fcm", "token": "fcm-token-1"}, nil, paired.Token)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"push":"ready"`) {
		t.Fatalf("register token status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodPut, "/api/v1/devices/me/push", map[string]string{"env": "gcm", "token": "x"}, nil, paired.Token); w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
		t.Fatalf("bad env status=%d", w.Code)
	}

	// Test push before a key is saved.
	if w := request(t, s, http.MethodPost, "/api/v1/admin/devices/"+paired.Device.ID+"/test-push", nil, cookie, ""); w.Code != http.StatusConflict {
		t.Fatalf("test push without key status=%d body=%s", w.Code, w.Body.String())
	}

	// Wrong key: saved, check says rejected.
	w = request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": "tkr_wrong_key_123456"}, cookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"rejected"`) {
		t.Fatalf("wrong key status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": "nope"}, cookie, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("malformed key status=%d", w.Code)
	}

	// Right key.
	w = request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": relayKey}, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("save key status=%d body=%s", w.Code, w.Body.String())
	}
	var st struct {
		Configured bool   `json:"configured"`
		KeyPrefix  string `json:"key_prefix"`
		Check      struct {
			Status    string   `json:"status"`
			KeyName   string   `json:"key_name"`
			Platforms []string `json:"platforms"`
		} `json:"check"`
		Devices struct{ Total, Encrypted, Ready, Waiting int } `json:"devices"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Configured || st.Check.Status != "ok" || st.Check.KeyName != "Test key" || st.Devices.Total != 2 || st.Devices.Encrypted != 1 || st.Devices.Ready != 1 {
		t.Fatalf("status=%s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), relayKey) {
		t.Fatal("full relay key leaked in status")
	}
	// The device sees the relay status and usage, never the key.
	me = request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token)
	if strings.Contains(me.Body.String(), "tkr_") {
		t.Fatalf("relay key reached the device: %s", me.Body.String())
	}
	if ri := devicePushRelay(t, me.Body.Bytes()); !ri.Configured || ri.Status != "ok" || ri.Plan != "free" || ri.Used != 3 ||
		ri.Limit == nil || *ri.Limit != 500 || ri.ResetsAt != "2099-01-01T00:00:00Z" || ri.CheckedAt == "" {
		t.Fatalf("devices/me relay after key: %s", me.Body.String())
	}

	// A Notification becomes one sealed push; nothing readable reaches the relay.
	_, tickerKey := createTicker(t, s, cookie)
	const secretTitle = "Backup finished on db-prod-7"
	if w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": secretTitle, "message": "42 GB in 3m"}, nil, tickerKey); w.Code != http.StatusCreated {
		t.Fatalf("notify status=%d body=%s", w.Code, w.Body.String())
	}
	pushes, raws := relay.waitPushes(t, 1)
	if strings.Contains(raws[0], "db-prod-7") || strings.Contains(raws[0], "42 GB") || strings.Contains(raws[0], "Backup") {
		t.Fatalf("relay saw plaintext: %s", raws[0])
	}
	targets := pushes[0]["targets"].([]any)
	if len(targets) != 1 {
		t.Fatalf("targets=%v", targets)
	}
	target := targets[0].(map[string]any)
	if target["platform"] != "android" || target["env"] != "fcm" || target["token"] != "fcm-token-1" {
		t.Fatalf("target=%v", target)
	}
	plain := openSealedV1(t, target["sealed"].(string), priv, paired.Device.ID, ed25519.PublicKey(signPub))
	var payload struct {
		V     int    `json:"v"`
		Event string `json:"event"`
		Tick  struct {
			Title string `json:"title"`
		} `json:"tick"`
	}
	if err := json.Unmarshal(plain, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.V != 1 || payload.Event != "notification.new" || payload.Tick.Title != secretTitle {
		t.Fatalf("payload=%s", plain)
	}
	// Another device's key cannot open it.
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if _, err := tryOpen(target["sealed"].(string), other, paired.Device.ID, signPub); err == nil {
		t.Fatal("a different device key opened the envelope")
	}

	// Test push goes out too.
	if w := request(t, s, http.MethodPost, "/api/v1/admin/devices/"+paired.Device.ID+"/test-push", nil, cookie, ""); w.Code != http.StatusAccepted {
		t.Fatalf("test push status=%d body=%s", w.Code, w.Body.String())
	}
	pushes, _ = relay.waitPushes(t, 2)
	tp := pushes[1]["targets"].([]any)[0].(map[string]any)
	if !strings.Contains(string(openSealedV1(t, tp["sealed"].(string), priv, paired.Device.ID, ed25519.PublicKey(signPub))), `"event":"test"`) {
		t.Fatal("test push payload")
	}
	// Usage from the push response reaches the device without another ping.
	deadline := time.Now().Add(5 * time.Second)
	for {
		me = request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token)
		if devicePushRelay(t, me.Body.Bytes()).Used == 102 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage after pushes: %s", me.Body.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Remove the key: nothing more goes out.
	if w := request(t, s, http.MethodDelete, "/api/v1/admin/push-relay", nil, cookie, ""); w.Code != http.StatusNoContent {
		t.Fatalf("remove key status=%d", w.Code)
	}
	request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "After removal"}, nil, tickerKey)
	time.Sleep(300 * time.Millisecond)
	relay.mu.Lock()
	n := len(relay.pushes)
	relay.mu.Unlock()
	if n != 2 {
		t.Fatalf("pushes after removal=%d", n)
	}
}

type devicePushRelayJSON struct {
	Configured bool   `json:"configured"`
	Status     string `json:"status"`
	Plan       string `json:"plan"`
	Used       int64  `json:"used_this_month"`
	Limit      *int64 `json:"monthly_cap"`
	ResetsAt   string `json:"resets_at"`
	CheckedAt  string `json:"checked_at"`
}

func devicePushRelay(t *testing.T, body []byte) devicePushRelayJSON {
	t.Helper()
	var out struct {
		Server struct {
			PushRelay *devicePushRelayJSON `json:"push_relay"`
		} `json:"server"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Server.PushRelay == nil {
		t.Fatalf("devices/me push_relay missing: %v %s", err, body)
	}
	return *out.Server.PushRelay
}

func tryOpen(sealed string, priv *ecdh.PrivateKey, deviceID string, signPub []byte) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return nil, err
	}
	body := raw[:len(raw)-64]
	ephPub, nonce := body[1:33], body[33:45]
	peer, _ := ecdh.X25519().NewPublicKey(ephPub)
	shared, err := priv.ECDH(peer)
	if err != nil {
		return nil, err
	}
	salt := append(append([]byte{}, ephPub...), priv.PublicKey().Bytes()...)
	key, _ := hkdf.Key(sha256.New, shared, salt, "tickify-sealed-v1", 32)
	aead, _ := chacha20poly1305.New(key)
	plain, err := aead.Open(nil, nonce, body[45:], []byte("tickify-sealed-v1:"+deviceID))
	if err != nil {
		return nil, errors.New("cannot open")
	}
	return plain, nil
}

func TestPushRelayUnsupportedPlatformWaits(t *testing.T) {
	const relayKey = "tkr_test_abcdefghijklmnop"
	relay := newFakeRelay(t, relayKey, "android")
	s, err := New(Config{
		DataDir: filepath.Join(t.TempDir(), "data"), AdminUser: "admin", AdminPassword: "test-password",
		SecretKey: "test-secret-key-with-at-least-32-bytes", PushRelayURL: relay.srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cookie := login(t, s)
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	_, code := createDevicePairing(t, s, cookie, testDeviceAdminPassword)
	w := request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code": code, "platform": "ios", "enc_public_key": base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
	}, nil, "")
	var paired struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &paired)
	request(t, s, http.MethodPut, "/api/v1/devices/me/push", map[string]string{"env": "apns-production", "token": "apns-token"}, nil, paired.Token)
	w = request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": relayKey}, cookie, "")
	if !strings.Contains(w.Body.String(), `"waiting":1`) || !strings.Contains(w.Body.String(), `"ready":0`) {
		t.Fatalf("status=%s", w.Body.String())
	}
	dl := request(t, s, http.MethodGet, "/api/v1/admin/devices", nil, cookie, "")
	if !strings.Contains(dl.Body.String(), `"push":"unsupported"`) {
		t.Fatalf("devices=%s", dl.Body.String())
	}
	_, tickerKey := createTicker(t, s, cookie)
	request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "x"}, nil, tickerKey)
	time.Sleep(300 * time.Millisecond)
	relay.mu.Lock()
	defer relay.mu.Unlock()
	if len(relay.pushes) != 0 {
		t.Fatalf("iOS device got a push while the relay has no APNs: %d", len(relay.pushes))
	}
}

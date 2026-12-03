package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/micazi/tickify-os/internal/core/logging"
)

type safeLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestAppStructuredLoggingLifecycleSecurityAndNoSecretLeakage(t *testing.T) {
	const (
		adminUser = "admin"
		adminPass = "AppLoggingSecretPass123!"
		newPass   = "AppLoggingNewPass456!"
		secretKey = "app-logging-test-secret-key-32bytes"
	)

	var buf safeLogBuf
	logger := logging.New(logging.Config{
		Level:        logging.LevelDebug,
		Format:       logging.FormatJSON,
		Output:       &buf,
		RedactValues: []string{adminPass, secretKey},
	})

	dist := fstest.MapFS{
		"index.html": {Data: []byte("<html>ok</html>")},
	}
	dataDir := t.TempDir()
	instance, err := newWithAssets(Config{
		DataDir:       dataDir,
		AdminUser:     adminUser,
		AdminPassword: adminPass,
		SecretKey:     secretKey,
		Logger:        logger,
	}, dist)
	if err != nil {
		t.Fatalf("newWithAssets: %v", err)
	}
	defer instance.Close()

	// 1. Login
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"`+adminPass+`"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRes := httptest.NewRecorder()
	instance.Handler().ServeHTTP(loginRes, loginReq)
	if loginRes.Code != http.StatusOK || len(loginRes.Result().Cookies()) == 0 {
		t.Fatalf("login failed: status=%d body=%s", loginRes.Code, loginRes.Body.String())
	}
	cookie := loginRes.Result().Cookies()[0]

	// 2. Create Ticker
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/tickers", strings.NewReader(`{"name":"Logger Test"}`))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.AddCookie(cookie)
	createRes := httptest.NewRecorder()
	instance.Handler().ServeHTTP(createRes, createReq)
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create ticker failed: status=%d body=%s", createRes.Code, createRes.Body.String())
	}
	var tickerBody struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := json.Unmarshal(createRes.Body.Bytes(), &tickerBody); err != nil {
		t.Fatal(err)
	}

	for _, check := range []struct {
		method, path string
		body         any
		cookie       *http.Cookie
		token        string
		want         int
	}{
		{"POST", "/api/v1/topics", map[string]any{"name": "Logs"}, cookie, "", 201},
		{"PUT", "/api/v1/tickers/" + tickerBody.ID + "/topics", map[string]any{"topics_restricted": true, "allowed_topics": []string{"Logs"}}, cookie, "", 200},
		{"DELETE", "/api/v1/topics/Logs", nil, cookie, "", 204},
		{"POST", "/api/v1/notify", map[string]any{"title": "Denied"}, nil, tickerBody.Key, 403},
	} {
		if w := request(t, instance, check.method, check.path, check.body, check.cookie, check.token); w.Code != check.want {
			t.Fatalf("%s %s: status=%d, want %d", check.method, check.path, w.Code, check.want)
		}
	}

	// 3. Revoke Ticker
	revokeReq := httptest.NewRequest(http.MethodDelete, "/api/v1/tickers/"+tickerBody.ID, nil)
	revokeReq.AddCookie(cookie)
	revokeRes := httptest.NewRecorder()
	instance.Handler().ServeHTTP(revokeRes, revokeReq)
	if revokeRes.Code != http.StatusNoContent {
		t.Fatalf("revoke ticker failed: status=%d", revokeRes.Code)
	}

	// 4. Change password
	pwReq := httptest.NewRequest(http.MethodPut, "/api/v1/admin/account/password",
		strings.NewReader(`{"current_password":"`+adminPass+`","new_password":"`+newPass+`"}`))
	pwReq.Header.Set("Content-Type", "application/json")
	pwReq.AddCookie(cookie)
	pwRes := httptest.NewRecorder()
	instance.Handler().ServeHTTP(pwRes, pwReq)
	if pwRes.Code != http.StatusOK || len(pwRes.Result().Cookies()) == 0 {
		t.Fatalf("password change failed: status=%d body=%s", pwRes.Code, pwRes.Body.String())
	}
	newCookie := pwRes.Result().Cookies()[0]

	// 5. Shutdown
	if err := instance.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 6. ResetAdminSecurityWithLogger
	if err := ResetAdminSecurityWithLogger(dataDir, adminPass, logger); err != nil {
		t.Fatalf("ResetAdminSecurityWithLogger: %v", err)
	}

	raw := buf.String()
	for _, secret := range []string{adminPass, newPass, secretKey, cookie.Value, newCookie.Value, tickerBody.Key} {
		if secret != "" && strings.Contains(raw, secret) {
			t.Fatalf("app logs leaked sensitive value %q:\n%s", secret, raw)
		}
	}

	var sawPersistence, sawLifecycle, sawSecurity bool
	topicAudits := map[string]bool{
		"topic created": false, "ticker topics updated": false, "topic deleted": false,
	}
	var sawTopicRejection bool
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid JSON log line: %v\n%s", err, line)
		}
		switch rec["category"] {
		case "persistence":
			sawPersistence = true
		case "lifecycle":
			sawLifecycle = true
		case "security":
			sawSecurity = true
			if msg, ok := rec["msg"].(string); ok {
				if _, expected := topicAudits[msg]; expected {
					topicAudits[msg] = true
				}
			}
			if rec["level"] == "WARN" && rec["status"] == float64(http.StatusForbidden) {
				sawTopicRejection = true
			}
		case "http", "watchdog":
		default:
			t.Fatalf("unexpected category %v in line: %s", rec["category"], line)
		}
	}
	for msg, seen := range topicAudits {
		if !seen {
			t.Errorf("missing security audit %q", msg)
		}
	}
	if !sawTopicRejection {
		t.Error("missing security warning for rejected Topic permission")
	}
	if !sawPersistence || !sawLifecycle || !sawSecurity {
		t.Fatalf("missing expected categories (persistence=%v lifecycle=%v security=%v):\n%s",
			sawPersistence, sawLifecycle, sawSecurity, raw)
	}
}

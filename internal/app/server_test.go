package app

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/entities"
)

func newTestServer(t *testing.T, dataDir string) *Server {
	t.Helper()
	s, err := New(Config{
		DataDir:       dataDir,
		AdminUser:     "admin",
		AdminPassword: "test-password",
		SecretKey:     "test-secret-key-with-at-least-32-bytes",
	})
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func request(t *testing.T, s *Server, method, path string, body any, cookie *http.Cookie, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(data)
	}
	r := httptest.NewRequest(method, path, reader)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return value
}

func login(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	w := request(t, s, http.MethodPost, "/api/v1/session", map[string]string{
		"username": "admin", "password": "test-password",
	}, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == "tickify_session" {
			if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("session cookie lacks HttpOnly or SameSite=Lax: %+v", cookie)
			}
			return cookie
		}
	}
	t.Fatal("login did not set tickify_session cookie")
	return nil
}

func createTicker(t *testing.T, s *Server, cookie *http.Cookie) (string, string) {
	t.Helper()
	w := request(t, s, http.MethodPost, "/api/v1/tickers", map[string]string{"name": "Backups"}, cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create Ticker status = %d, body = %s", w.Code, w.Body.String())
	}
	result := decode[struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}](t, w)
	if result.ID == "" || !strings.HasPrefix(result.Key, "tk_live_") {
		t.Fatalf("create Ticker result = %+v", result)
	}
	return result.ID, result.Key
}

func TestOneTimeTickMainFlowAndRestart(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dataDir)
	cookie := login(t, s)
	tickerID, key := createTicker(t, s, cookie)

	if w := request(t, s, http.MethodPost, "/api/v1/topics", map[string]any{"name": "backup"}, cookie, ""); w.Code != http.StatusCreated {
		t.Fatalf("create topic status = %d, body = %s", w.Code, w.Body.String())
	}
	w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]any{
		"title": "Backups", "message": "Backup finished", "priority": "high", "topics": []string{"backup"},
	}, nil, key)
	if w.Code != http.StatusCreated {
		t.Fatalf("notify status = %d, body = %s", w.Code, w.Body.String())
	}
	created := decode[struct {
		ID            string `json:"id"`
		EventSequence int64  `json:"event_sequence"`
	}](t, w)
	if created.ID == "" || created.EventSequence < 1 {
		t.Fatalf("notify result = %+v", created)
	}

	feed := request(t, s, http.MethodGet, "/api/v1/feed", nil, cookie, "")
	if feed.Code != http.StatusOK {
		t.Fatalf("feed status = %d, body = %s", feed.Code, feed.Body.String())
	}
	items := decode[struct {
		Items []struct {
			ID       string   `json:"id"`
			TickerID string   `json:"ticker_id"`
			Title    string   `json:"title"`
			Message  string   `json:"message"`
			Priority string   `json:"priority"`
			Topics   []string `json:"topics"`
		} `json:"items"`
	}](t, feed)
	if len(items.Items) != 1 {
		t.Fatalf("feed items = %d, want 1", len(items.Items))
	}
	item := items.Items[0]
	if item.ID != created.ID || item.TickerID != tickerID || item.Title != "Backups" || item.Message != "Backup finished" || item.Priority != "high" || len(item.Topics) != 1 || item.Topics[0] != "backup" {
		t.Fatalf("saved Tick = %+v", item)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close first server: %v", err)
	}
	restarted := newTestServer(t, dataDir)
	restartedCookie := login(t, restarted)
	feed = request(t, restarted, http.MethodGet, "/api/v1/feed", nil, restartedCookie, "")
	if feed.Code != http.StatusOK || !strings.Contains(feed.Body.String(), created.ID) {
		t.Fatalf("Tick missing after restart: status=%d body=%s", feed.Code, feed.Body.String())
	}
	w = request(t, restarted, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": "Second run"}, nil, key)
	if w.Code != http.StatusCreated {
		t.Fatalf("Ticker Key stopped working after restart: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRelativeDataDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	newTestServer(t, "./data")
	if _, err := os.Stat(filepath.Join("data", "tickify.db")); err != nil {
		t.Fatalf("relative data directory did not create SQLite database: %v", err)
	}
}

func TestAuthenticationAndValidationRegressions(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	badLogin := request(t, s, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": "wrong"}, nil, "")
	if badLogin.Code != http.StatusUnauthorized || len(badLogin.Result().Cookies()) != 0 {
		t.Fatalf("wrong password: status=%d cookies=%v", badLogin.Code, badLogin.Result().Cookies())
	}
	if w := request(t, s, http.MethodGet, "/api/v1/feed", nil, nil, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated feed status=%d, want 401", w.Code)
	}
	if w := request(t, s, http.MethodPost, "/api/v1/tickers", map[string]string{"name": "Backups"}, nil, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated Ticker creation status=%d, want 401", w.Code)
	}
	cookie := login(t, s)
	tampered := *cookie
	tampered.Value += "x"
	if w := request(t, s, http.MethodGet, "/api/v1/feed", nil, &tampered, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("tampered session status=%d, want 401", w.Code)
	}
	_, key := createTicker(t, s, cookie)
	tests := []struct {
		name  string
		body  any
		token string
		want  int
	}{
		{"missing key", map[string]string{"title": "Test", "message": "hello"}, "", http.StatusUnauthorized},
		{"wrong key", map[string]string{"title": "Test", "message": "hello"}, "tk_live_invalid", http.StatusUnauthorized},
		{"empty title", map[string]string{"title": "", "message": ""}, key, http.StatusBadRequest},
		{"invalid priority", map[string]string{"title": "Test", "message": "hello", "priority": "critical"}, key, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := request(t, s, http.MethodPost, "/api/v1/notify", tt.body, nil, tt.token)
			if w.Code != tt.want {
				t.Fatalf("status=%d body=%s, want %d", w.Code, w.Body.String(), tt.want)
			}
		})
	}
	list := request(t, s, http.MethodGet, "/api/v1/tickers", nil, cookie, "")
	if list.Code != http.StatusOK || strings.Contains(list.Body.String(), key) || strings.Contains(list.Body.String(), "key_hash") {
		t.Fatalf("Ticker list leaks key or fails: status=%d body=%s", list.Code, list.Body.String())
	}
	databaseFiles, err := filepath.Glob(filepath.Join(s.dataDir, "tickify.db*"))
	if err != nil || len(databaseFiles) == 0 {
		t.Fatalf("find SQLite files: files=%v err=%v", databaseFiles, err)
	}
	for _, path := range databaseFiles {
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte(key)) {
			t.Fatalf("Ticker Key is readable in %s or file cannot be read: %v", path, err)
		}
	}
}

func TestSecureCookieConfiguration(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))

	httpReq := httptest.NewRequest(http.MethodPost, "http://example.com/api/v1/session", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	httpReq.Header.Set("Content-Type", "application/json")
	httpRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(httpRec, httpReq)
	if httpRec.Code != http.StatusOK {
		t.Fatalf("http login status=%d body=%s", httpRec.Code, httpRec.Body.String())
	}
	if c := sessionCookieFrom(t, httpRec); c.Secure {
		t.Fatalf("plain HTTP request should not set Secure cookie, got %+v", c)
	}

	httpsReq := httptest.NewRequest(http.MethodPost, "https://example.com/api/v1/session", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	httpsReq.Header.Set("Content-Type", "application/json")
	httpsRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(httpsRec, httpsReq)
	if httpsRec.Code != http.StatusOK {
		t.Fatalf("https login status=%d body=%s", httpsRec.Code, httpsRec.Body.String())
	}
	if c := sessionCookieFrom(t, httpsRec); !c.Secure {
		t.Fatalf("direct TLS HTTPS request did not set Secure cookie, got %+v", c)
	}
}

func TestTickerKeyRevocation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	id, key := createTicker(t, s, cookie)
	w := request(t, s, http.MethodDelete, "/api/v1/tickers/"+id, nil, cookie, "")
	if w.Code != http.StatusNoContent {
		t.Fatalf("revoke status=%d body=%s", w.Code, w.Body.String())
	}
	w = request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": "should fail"}, nil, key)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestFeedStreamEndToEnd(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)

	unauth, err := http.Get(httpServer.URL + "/api/v1/stream")
	if err != nil {
		t.Fatal(err)
	}
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated stream status=%d", unauth.StatusCode)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	streamReq, err := http.NewRequest(http.MethodGet, httpServer.URL+"/api/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	streamReq.AddCookie(cookie)
	stream, err := client.Do(streamReq)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream status=%d type=%q", stream.StatusCode, stream.Header.Get("Content-Type"))
	}

	w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": "Live tick"}, nil, key)
	if w.Code != http.StatusCreated {
		t.Fatalf("notify status=%d body=%s", w.Code, w.Body.String())
	}
	line, err := readFirstSSEDataLine(stream.Body)
	if err != nil || !strings.HasPrefix(line, "data: ") || !strings.Contains(line, "Live tick") {
		t.Fatalf("stream line=%q err=%v", line, err)
	}
}

func readFirstSSEDataLine(body io.Reader) (string, error) {
	reader := bufio.NewReader(body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		if line == "\n" || strings.HasPrefix(line, ":") {
			continue
		}
		return line, nil
	}
}

func TestReverseProxiedLoginSetsSecureCookieAndOrigin(t *testing.T) {
	var logBuf bytes.Buffer
	logger := logging.New(logging.Config{Level: logging.LevelInfo, Format: logging.FormatJSON, Output: &logBuf})
	s, err := New(Config{
		DataDir:          filepath.Join(t.TempDir(), "data"),
		AdminUser:        "admin",
		AdminPassword:    "test-password",
		SecretKey:        "test-secret-key-with-at-least-32-bytes",
		IsReverseProxied: true,
		Logger:           logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	if !strings.Contains(logBuf.String(), "reverse proxy mode enabled") {
		t.Fatalf("expected reverse proxy startup warning in logs, got %s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), `"admin_login_rate_limit":true`) {
		t.Fatalf("expected admin_login_rate_limit=true in startup logs, got %s", logBuf.String())
	}
	if strings.Contains(logBuf.String(), "admin login rate limiting disabled") {
		t.Fatalf("unexpected disabled rate limit warning in default logs, got %s", logBuf.String())
	}

	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "test-password"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://tickify.example.com")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "tickify.example.com")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", rec.Code, rec.Body.String())
	}

	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "tickify_session" {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || !sessionCookie.Secure {
		t.Fatalf("expected Secure session cookie under X-Forwarded-Proto=https, got %+v", sessionCookie)
	}

	sysReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/system", nil)
	sysReq.AddCookie(sessionCookie)
	sysReq.Header.Set("X-Forwarded-Proto", "https")
	sysReq.Header.Set("X-Forwarded-Host", "tickify.example.com")
	sysRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(sysRec, sysReq)
	if sysRec.Code != http.StatusOK || !strings.Contains(sysRec.Body.String(), `"https://tickify.example.com"`) {
		t.Fatalf("system=%d body=%s", sysRec.Code, sysRec.Body.String())
	}
}

func TestWebAndOpenAPI(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	page := request(t, s, http.MethodGet, "/", nil, nil, "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Tickify") {
		t.Fatalf("web page status=%d body=%s", page.Code, page.Body.String())
	}
	assetPath := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindStringSubmatch(page.Body.String())
	if len(assetPath) != 2 {
		t.Fatalf("dashboard script missing from HTML: %s", page.Body.String())
	}
	asset := request(t, s, http.MethodGet, assetPath[1], nil, nil, "")
	if asset.Code != http.StatusOK || !strings.Contains(asset.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("dashboard script status=%d type=%q", asset.Code, asset.Header().Get("Content-Type"))
	}
	spec := request(t, s, http.MethodGet, "/openapi.json", nil, nil, "")
	if spec.Code != http.StatusOK || !strings.Contains(spec.Body.String(), "/api/v1/notify") {
		t.Fatalf("OpenAPI status=%d body=%s", spec.Code, spec.Body.String())
	}
}

func TestFeedNewestFirst(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)
	for i := 1; i <= 3; i++ {
		w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": fmt.Sprintf("Tick %d", i)}, nil, key)
		if w.Code != http.StatusCreated {
			t.Fatalf("notify %d: status=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	feed := request(t, s, http.MethodGet, "/api/v1/feed", nil, cookie, "")
	var result struct {
		Items []struct {
			Message string `json:"message"`
		} `json:"items"`
	}
	if err := json.Unmarshal(feed.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 3 || result.Items[0].Message != "Tick 3" || result.Items[2].Message != "Tick 1" {
		t.Fatalf("feed order = %+v", result.Items)
	}
}

func TestSequenceOrderAcrossRapidTicks(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)
	var sequenceIDs []int64
	for i := 0; i < 2; i++ {
		w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": "same second"}, nil, key)
		if w.Code != http.StatusCreated {
			t.Fatalf("notify status=%d body=%s", w.Code, w.Body.String())
		}
		created := decode[struct {
			EventSequence int64 `json:"event_sequence"`
		}](t, w)
		sequenceIDs = append(sequenceIDs, created.EventSequence)
	}
	if sequenceIDs[1] <= sequenceIDs[0] {
		t.Fatalf("sequence IDs do not increase: %v", sequenceIDs)
	}
	feed := request(t, s, http.MethodGet, "/api/v1/feed", nil, cookie, "")
	result := decode[struct {
		Items []struct {
			EventSequence int64 `json:"event_sequence"`
		} `json:"items"`
	}](t, feed)
	if len(result.Items) != 2 || result.Items[0].EventSequence != sequenceIDs[1] || result.Items[1].EventSequence != sequenceIDs[0] {
		t.Fatalf("feed sequence order = %+v, sent IDs = %v", result.Items, sequenceIDs)
	}
}

func TestStreamOverflowRequestsRefresh(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	updates, unsub := s.hub.Subscribe()
	defer unsub()
	for i := range 17 {
		s.broadcast(entities.Tick{ID: fmt.Sprintf("tick-%d", i)})
	}
	select {
	case event := <-updates:
		if !event.Refresh {
			t.Fatalf("overflow event = %#v, want refresh", event)
		}
	default:
		t.Fatal("overflow left no event for subscriber")
	}
}

func TestSQLiteAcknowledgedWritesUseFullSync(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	var level int
	if err := s.store.DB().QueryRow("PRAGMA synchronous").Scan(&level); err != nil {
		t.Fatal(err)
	}
	if level != 2 {
		t.Fatalf("SQLite synchronous=%d, want FULL (2)", level)
	}
}

func TestTickerLookupFailureIsRetryable(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := createTicker(t, s, cookie)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Test", "message": "retry me"}, nil, key)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("database failure status=%d body=%s, want 500", w.Code, w.Body.String())
	}
}

func TestStreamOverflowWithConcurrentConsumerCannotBlockBroadcaster(t *testing.T) {
	hub := realtime.NewHub()
	defer hub.Close()
	updates, unsub := hub.Subscribe()
	defer unsub()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-updates:
			case <-stop:
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100000; i++ {
			hub.Publish(entities.Tick{ID: "update"})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent overflow stalled broadcasts")
	}
}

func TestDashboardFavicons(t *testing.T) {
	s := newTestServer(t, t.TempDir())

	index := request(t, s, http.MethodGet, "/", nil, nil, "")
	if index.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", index.Code)
	}
	body := index.Body.String()
	for _, want := range []string{"/favicon-32-light.png", "/favicon-32-dark.png", "/apple-touch-icon.png"} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET / body missing %q", want)
		}
	}

	for _, path := range []string{"/favicon-32-light.png", "/favicon-32-dark.png", "/apple-touch-icon.png", "/favicon.ico"} {
		w := request(t, s, http.MethodGet, path, nil, nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "image/png") {
			t.Fatalf("GET %s Content-Type = %q, want image/png", path, ct)
		}
		if w.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", path)
		}
	}

	missing := request(t, s, http.MethodGet, "/nonexistent.png", nil, nil, "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("GET /nonexistent.png status = %d, want 404", missing.Code)
	}
}

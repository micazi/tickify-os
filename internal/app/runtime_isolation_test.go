package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	instanceSecret    = "test-secret-key-with-at-least-32-bytes"
	firstPassword     = "test-password"
	secondPassword    = "other-password-123456"
	secondRelayKey    = "tkr_test_abcdefghijklmnop"
	credentialTimeout = 5 * time.Second
)

// Both instances share the secret key and user name, so that only their own
// data keeps them apart.
func instanceConfig(dir, password, title, relayURL string) Config {
	return Config{
		DataDir: dir, AdminUser: "admin", AdminPassword: password,
		SecretKey: instanceSecret, ServerTitle: title, PushRelayURL: relayURL,
	}
}

func mustOpen(t *testing.T, open func(Config) (*App, error), cfg Config) *App {
	t.Helper()
	a, err := open(cfg)
	if err != nil {
		t.Fatalf("open instance: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a
}

func loginWith(t *testing.T, s *Server, password string) *http.Cookie {
	t.Helper()
	w := request(t, s, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": password}, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d: %s", w.Code, w.Body.String())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "tickify_session" {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

type populated struct {
	cookie                               *http.Cookie
	tickerID, tickerKey                  string
	topic                                string
	deviceID, deviceToken                string
	pendingPairingID, pendingPairingCode string
	progressExternalID, failedProgressID string
	decisionID                           string
	logo                                 []byte
}

func mustStatus(t *testing.T, w *httptest.ResponseRecorder, want int) *httptest.ResponseRecorder {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status=%d, want %d: %s", w.Code, want, w.Body.String())
	}
	return w
}

func pairEncryptedDevice(t *testing.T, s *Server, code string) (id, token string) {
	t.Helper()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	w := mustStatus(t, request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{
		"code": code, "platform": "android",
		"enc_public_key": base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
	}, nil, ""), http.StatusCreated)
	paired := decode[struct {
		Device struct {
			ID string `json:"id"`
		} `json:"device"`
		Token string `json:"token"`
	}](t, w)
	return paired.Device.ID, paired.Token
}

// populate gives an instance one of everything that a route can name.
func populate(t *testing.T, s *Server, password string) populated {
	t.Helper()
	p := populated{cookie: loginWith(t, s, password), topic: "second-topic", progressExternalID: "second-job"}
	mustStatus(t, request(t, s, http.MethodPost, "/api/v1/topics", map[string]string{"name": p.topic}, p.cookie, ""), http.StatusCreated)
	p.tickerID, p.tickerKey = createTicker(t, s, p.cookie)
	_, code := createDevicePairing(t, s, p.cookie, password)
	p.deviceID, p.deviceToken = pairEncryptedDevice(t, s, code)
	p.pendingPairingID, p.pendingPairingCode = createDevicePairing(t, s, p.cookie, password)

	mustStatus(t, request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": "Second notice"}, nil, p.tickerKey), http.StatusCreated)
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/progress/"+p.progressExternalID, map[string]any{
		"title": "Second job", "progress_type": "percentage", "percentage": 10, "sequence": 1,
	}, nil, p.tickerKey), http.StatusCreated)
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/progress/second-failed", map[string]any{
		"title": "Second failure", "progress_type": "percentage", "percentage": 10, "sequence": 1,
	}, nil, p.tickerKey), http.StatusCreated)
	failed := mustStatus(t, request(t, s, http.MethodPut, "/api/v1/progress/second-failed", map[string]any{
		"title": "Second failure", "progress_type": "percentage", "percentage": 10, "sequence": 2, "status": "failed",
	}, nil, p.tickerKey), http.StatusOK)
	p.failedProgressID = decode[struct {
		ID string `json:"id"`
	}](t, failed).ID
	decision := mustStatus(t, request(t, s, http.MethodPost, "/api/v1/decide", map[string]any{
		"request_id": "second-request", "title": "Second question",
		"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
		"deadline_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}, nil, p.tickerKey), http.StatusCreated)
	p.decisionID = decode[struct {
		ID string `json:"id"`
	}](t, decision).ID

	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/admin/appearance/colors", map[string]string{"light_primary": "#123456", "dark_primary": "#abcdef"}, p.cookie, ""), http.StatusOK)
	var logo bytes.Buffer
	if err := png.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	p.logo = logo.Bytes()
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/admin/appearance/logo/light", map[string]string{
		"mime_type": "image/png", "data": base64.StdEncoding.EncodeToString(p.logo),
	}, p.cookie, ""), http.StatusOK)
	mustStatus(t, request(t, s, http.MethodPut, "/api/v1/admin/push-relay", map[string]string{"key": secondRelayKey}, p.cookie, ""), http.StatusOK)
	return p
}

// databaseDump returns every row of every table, read through its own handle.
func databaseDump(t *testing.T, dataDir string) string {
	t.Helper()
	db := openSideDatabase(t, dataDir)
	var tables []string
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	var out strings.Builder
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		var lines []string
		for rows.Next() {
			values := make([]any, len(columns))
			for i := range values {
				values[i] = new(any)
			}
			if err := rows.Scan(values...); err != nil {
				t.Fatal(err)
			}
			var line strings.Builder
			for i, v := range values {
				fmt.Fprintf(&line, "%s=%v;", columns[i], *v.(*any))
			}
			lines = append(lines, line.String())
		}
		rows.Close()
		sort.Strings(lines)
		fmt.Fprintf(&out, "[%s]\n%s\n", table, strings.Join(lines, "\n"))
	}
	return out.String()
}

func openSideDatabase(t *testing.T, dataDir string) *sql.DB {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(dataDir, "tickify.db"))
	if err != nil {
		t.Fatal(err)
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type routeCase struct {
	params map[string]string
	query  string
	body   any
	// public is set for routes that answer without a credential of this
	// instance; it checks that the answer comes from this instance.
	public func(t *testing.T, s *Server)
}

// Nothing that belongs to one runtime is accepted by another, on any
// route.
func TestRuntimesStayApartOnEveryRoute(t *testing.T) {
	relay := newFakeRelay(t, secondRelayKey, "android")
	open, routes := prebuiltServer(t)
	firstDir, secondDir := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	first := mustOpen(t, open, instanceConfig(firstDir, firstPassword, "Alpha", relay.srv.URL))
	second := mustOpen(t, open, instanceConfig(secondDir, secondPassword, "Bravo", relay.srv.URL))
	b := populate(t, second, secondPassword)

	static := func(path, want string) func(*testing.T, *Server) {
		return func(t *testing.T, s *Server) {
			w := mustStatus(t, request(t, s, http.MethodGet, path, nil, b.cookie, ""), http.StatusOK)
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s does not contain %q: %s", path, want, w.Body.String())
			}
		}
	}
	answers := func(path string) func(*testing.T, *Server) { return static(path, "") }
	pairingBody := map[string]string{"code": b.pendingPairingCode, "platform": "android"}
	cases := map[string]routeCase{
		"GET /healthz":              {public: static("/healthz", `"ok"`)},
		"GET /openapi.json":         {public: answers("/openapi.json")},
		"GET /openapi.yaml":         {public: answers("/openapi.yaml")},
		"GET /openapi-3.0.json":     {public: answers("/openapi-3.0.json")},
		"GET /openapi-3.0.yaml":     {public: answers("/openapi-3.0.yaml")},
		"GET /docs":                 {public: answers("/docs")},
		"GET /schemas/{schema}":     {public: answers("/schemas/TickResponse.json")},
		"GET /assets/":              {public: static("/assets/app.js", "asset file")},
		"GET /favicon-32-light.png": {public: static("/favicon-32-light.png", "light icon")},
		"GET /favicon-32-dark.png":  {public: static("/favicon-32-dark.png", "dark icon")},
		"GET /apple-touch-icon.png": {public: static("/apple-touch-icon.png", "touch icon")},
		"GET /favicon.ico":          {public: static("/favicon.ico", "light icon")},
		"GET /":                     {public: static("/", "dashboard page")},
		"GET /api/v1/appearance": {public: func(t *testing.T, s *Server) {
			w := mustStatus(t, request(t, s, http.MethodGet, "/api/v1/appearance", nil, b.cookie, ""), http.StatusOK)
			body := w.Body.String()
			if !strings.Contains(body, "Alpha") || strings.Contains(body, "Bravo") || strings.Contains(body, "#123456") {
				t.Errorf("appearance is not this instance's own: %s", body)
			}
		}},
		"GET /api/v1/appearance/logo/{mode}": {public: func(t *testing.T, s *Server) {
			own := mustStatus(t, request(t, second, http.MethodGet, "/api/v1/appearance/logo/light", nil, nil, ""), http.StatusOK)
			if !bytes.Equal(own.Body.Bytes(), b.logo) {
				t.Fatal("the other instance does not serve its own logo")
			}
			w := mustStatus(t, request(t, s, http.MethodGet, "/api/v1/appearance/logo/light", nil, b.cookie, ""), http.StatusOK)
			if bytes.Equal(w.Body.Bytes(), b.logo) {
				t.Error("served the other instance's logo")
			}
		}},
		"POST /api/v1/session": {public: func(t *testing.T, s *Server) {
			w := request(t, s, http.MethodPost, "/api/v1/session", map[string]string{"username": "admin", "password": secondPassword}, b.cookie, "")
			if w.Code != http.StatusUnauthorized || len(w.Result().Cookies()) != 0 {
				t.Errorf("other instance's password: status=%d cookies=%v", w.Code, w.Result().Cookies())
			}
		}},
		"POST /api/v1/devices/pair": {public: func(t *testing.T, s *Server) {
			w := request(t, s, http.MethodPost, "/api/v1/devices/pair", pairingBody, b.cookie, "")
			if w.Code < 400 || w.Code >= 500 || strings.Contains(w.Body.String(), "tkd_") {
				t.Errorf("other instance's pairing code: status=%d body=%s", w.Code, w.Body.String())
			}
		}},

		"POST /api/v1/tickers":                {body: map[string]string{"name": "intruder"}},
		"GET /api/v1/tickers":                 {},
		"DELETE /api/v1/tickers/{id}":         {params: map[string]string{"id": b.tickerID}},
		"PUT /api/v1/tickers/{id}/topics":     {params: map[string]string{"id": b.tickerID}, body: map[string]any{"topics_restricted": true, "allowed_topics": []string{}}},
		"GET /api/v1/topics":                  {},
		"POST /api/v1/topics":                 {body: map[string]string{"name": "intruder"}},
		"DELETE /api/v1/topics/{name}":        {params: map[string]string{"name": b.topic}},
		"GET /api/v1/feed":                    {},
		"POST /api/v1/feed/history/preview":   {body: map[string]any{"all": true}},
		"POST /api/v1/feed/history/delete":    {body: map[string]any{"all": true, "confirmation": "x"}},
		"POST /api/v1/decisions/{id}/respond": {params: map[string]string{"id": b.decisionID}, body: map[string]string{"option_id": "yes"}},
		"POST /api/v1/progress/{id}/ack":      {params: map[string]string{"id": b.failedProgressID}},
		"GET /api/v1/stream":                  {},

		"GET /api/v1/admin/account":                   {},
		"PUT /api/v1/admin/account/password":          {body: map[string]string{"current_password": secondPassword, "new_password": "replaced-password-1"}},
		"PUT /api/v1/admin/preferences":               {body: map[string]string{"language": "de", "theme_mode": "dark", "time_zone": "UTC"}},
		"GET /api/v1/admin/system":                    {},
		"POST /api/v1/session/logout":                 {},
		"POST /api/v1/admin/sessions/revoke-others":   {},
		"GET /api/v1/admin/sessions":                  {},
		"POST /api/v1/admin/2fa/setup":                {body: map[string]string{"password": secondPassword}},
		"POST /api/v1/admin/2fa/confirm":              {body: map[string]string{"code": "123456"}},
		"DELETE /api/v1/admin/2fa":                    {body: map[string]string{"password": secondPassword, "code": "123456"}},
		"POST /api/v1/admin/2fa/recovery-codes":       {body: map[string]string{"password": secondPassword, "code": "123456"}},
		"PUT /api/v1/admin/appearance/colors":         {body: map[string]string{"light_primary": "#000000", "dark_primary": "#ffffff"}},
		"PUT /api/v1/admin/appearance/logo/{mode}":    {params: map[string]string{"mode": "light"}, body: map[string]string{"mime_type": "image/png", "data": base64.StdEncoding.EncodeToString(b.logo)}},
		"DELETE /api/v1/admin/appearance/logo/{mode}": {params: map[string]string{"mode": "light"}},

		"GET /api/v1/admin/devices":                  {},
		"POST /api/v1/admin/devices/pairings":        {body: map[string]string{"password": secondPassword}},
		"GET /api/v1/admin/devices/pairings/{id}":    {params: map[string]string{"id": b.pendingPairingID}},
		"DELETE /api/v1/admin/devices/pairings/{id}": {params: map[string]string{"id": b.pendingPairingID}},
		"PATCH /api/v1/admin/devices/{id}":           {params: map[string]string{"id": b.deviceID}, body: map[string]string{"name": "intruder"}},
		"DELETE /api/v1/admin/devices/{id}":          {params: map[string]string{"id": b.deviceID}},
		"POST /api/v1/admin/devices/revoke-all":      {},
		"GET /api/v1/devices/me":                     {},
		"DELETE /api/v1/devices/me":                  {},
		"GET /api/v1/admin/push-relay":               {},
		"PUT /api/v1/admin/push-relay":               {body: map[string]string{"key": "tkr_intruder_123456789"}},
		"DELETE /api/v1/admin/push-relay":            {},
		"POST /api/v1/admin/push-relay/test":         {},
		"POST /api/v1/admin/devices/{id}/test-push":  {params: map[string]string{"id": b.deviceID}},
		"PUT /api/v1/devices/me/push":                {body: map[string]string{"env": "fcm", "token": "intruder"}},
		"DELETE /api/v1/devices/me/push":             {},

		"POST /api/v1/notify": {body: map[string]string{"title": "intruder"}},
		"PUT /api/v1/progress/{external_id}": {params: map[string]string{"external_id": b.progressExternalID}, body: map[string]any{
			"title": "intruder", "progress_type": "percentage", "percentage": 90, "sequence": 2,
		}},
		"GET /api/v1/progress/{external_id}": {params: map[string]string{"external_id": b.progressExternalID}},
		"POST /api/v1/decide": {body: map[string]any{
			"request_id": "intruder", "title": "intruder",
			"options":     []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
			"deadline_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		}},
		"GET /api/v1/decisions/{id}":    {params: map[string]string{"id": b.decisionID}},
		"DELETE /api/v1/decisions/{id}": {params: map[string]string{"id": b.decisionID}},
	}

	listed := map[string]bool{}
	for _, route := range routes {
		listed[route] = true
		if _, ok := cases[route]; !ok {
			t.Errorf("route %q has no isolation case", route)
		}
	}
	for route := range cases {
		if !listed[route] {
			t.Errorf("isolation case %q is not a listed route", route)
		}
	}

	before := databaseDump(t, secondDir)
	for _, route := range routes {
		c, ok := cases[route]
		if !ok {
			continue
		}
		t.Run(route, func(t *testing.T) {
			if c.public != nil {
				c.public(t, first)
				return
			}
			method, path, _ := strings.Cut(route, " ")
			for name, value := range c.params {
				path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(value))
			}
			for label, bearer := range map[string]string{"device token": b.deviceToken, "ticker key": b.tickerKey} {
				var body io.Reader
				if c.body != nil {
					raw, err := json.Marshal(c.body)
					if err != nil {
						t.Fatal(err)
					}
					body = bytes.NewReader(raw)
				}
				ctx, cancel := context.WithTimeout(context.Background(), credentialTimeout)
				r := httptest.NewRequest(method, path+c.query, body).WithContext(ctx)
				if c.body != nil {
					r.Header.Set("Content-Type", "application/json")
				}
				r.AddCookie(b.cookie)
				r.Header.Set("Authorization", "Bearer "+bearer)
				w := httptest.NewRecorder()
				first.Handler().ServeHTTP(w, r)
				cancel()
				if w.Code != http.StatusUnauthorized {
					t.Errorf("cookie and %s: status=%d, want 401: %s", label, w.Code, w.Body.String())
				}
			}
			// The cookie alone, for routes that look at Authorization first.
			var body any
			if c.body != nil {
				body = c.body
			}
			ctx, cancel := context.WithTimeout(context.Background(), credentialTimeout)
			defer cancel()
			var reader io.Reader
			if body != nil {
				raw, _ := json.Marshal(body)
				reader = bytes.NewReader(raw)
			}
			r := httptest.NewRequest(method, path+c.query, reader).WithContext(ctx)
			if body != nil {
				r.Header.Set("Content-Type", "application/json")
			}
			r.AddCookie(b.cookie)
			w := httptest.NewRecorder()
			first.Handler().ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Errorf("cookie alone: status=%d, want 401: %s", w.Code, w.Body.String())
			}
		})
	}
	if after := databaseDump(t, secondDir); after != before {
		t.Errorf("the other instance's data changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// events reads an open live stream and delivers each data line.
func events(t *testing.T, host string, cookie *http.Cookie) (lines <-chan string, closed <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+"/api/v1/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("stream status=%d", res.StatusCode)
	}
	out, done := make(chan string, 64), make(chan struct{})
	reader := bufio.NewReader(res.Body)
	if first, err := reader.ReadString('\n'); err != nil || !strings.Contains(first, "connected") {
		t.Fatalf("stream greeting=%q err=%v", first, err)
	}
	go func() {
		defer close(done)
		defer res.Body.Close()
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "data:") {
				out <- line
			}
		}
	}()
	return out, done
}

func nextEvent(t *testing.T, lines <-chan string, want string) {
	t.Helper()
	select {
	case line := <-lines:
		if !strings.Contains(line, want) {
			t.Fatalf("next event=%s, want one for %q", line, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("no event for %q", want)
	}
}

type awaitResult struct {
	status int
	body   string
}

func startAwait(t *testing.T, host, key, requestID string) <-chan awaitResult {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"request_id": requestID, "title": requestID, "timeout_seconds": 120,
		"options": []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}},
	})
	req, err := http.NewRequest(http.MethodPost, host+"/api/v1/decide?await=true", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	out := make(chan awaitResult, 1)
	go func() {
		res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
		if err != nil {
			out <- awaitResult{0, err.Error()}
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		out <- awaitResult{res.StatusCode, string(body)}
	}()
	return out
}

func stillWaiting(t *testing.T, ch <-chan awaitResult, what string) {
	t.Helper()
	select {
	case r := <-ch:
		t.Fatalf("%s: await returned early: %d %s", what, r.status, r.body)
	case <-time.After(300 * time.Millisecond):
	}
}

func finished(t *testing.T, ch <-chan awaitResult) awaitResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("await did not return")
		return awaitResult{}
	}
}

func awaitingID(t *testing.T, dataDir, requestID string) string {
	t.Helper()
	db := openSideDatabase(t, dataDir)
	deadline := time.Now().Add(3 * time.Second)
	for {
		var id string
		err := db.QueryRow(`SELECT tick_id FROM decisions WHERE request_id=?`, requestID).Scan(&id)
		if err == nil {
			return id
		}
		if time.Now().After(deadline) {
			t.Fatalf("Decision %q was not saved: %v", requestID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Live events and awaits stay inside their instance, and closing one
// instance leaves the other's streams open.
func TestRuntimesKeepLiveEventsAndAwaitsApart(t *testing.T) {
	open, _ := prebuiltServer(t)
	firstDir, secondDir := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	first := mustOpen(t, open, instanceConfig(firstDir, firstPassword, "Alpha", ""))
	second := mustOpen(t, open, instanceConfig(secondDir, secondPassword, "Bravo", ""))
	firstCookie, secondCookie := loginWith(t, first, firstPassword), loginWith(t, second, secondPassword)
	_, firstKey := createTicker(t, first, firstCookie)
	_, secondKey := createTicker(t, second, secondCookie)

	firstHost := httptest.NewServer(first.Handler())
	secondHost := httptest.NewServer(second.Handler())
	// Cleanups run last-first: close the instances so that their streams and
	// awaits end before the test hosts wait for them.
	t.Cleanup(secondHost.Close)
	t.Cleanup(firstHost.Close)
	t.Cleanup(func() { _ = first.Close(); _ = second.Close() })

	firstLines, firstClosed := events(t, firstHost.URL, firstCookie)
	secondLines, secondClosed := events(t, secondHost.URL, secondCookie)
	notify := func(s *Server, key, title string) {
		mustStatus(t, request(t, s, http.MethodPost, "/api/v1/notify", map[string]string{"title": title}, nil, key), http.StatusCreated)
	}
	notify(second, secondKey, "only-bravo")
	nextEvent(t, secondLines, "only-bravo")
	notify(first, firstKey, "only-alpha")
	nextEvent(t, firstLines, "only-alpha")

	firstAwait := startAwait(t, firstHost.URL, firstKey, "alpha-question")
	secondAwait := startAwait(t, secondHost.URL, secondKey, "bravo-question")
	awaitingID(t, firstDir, "alpha-question")
	secondID := awaitingID(t, secondDir, "bravo-question")
	nextEvent(t, firstLines, "alpha-question")
	nextEvent(t, secondLines, "bravo-question")

	mustStatus(t, request(t, second, http.MethodPost, "/api/v1/decisions/"+secondID+"/respond", map[string]string{"option_id": "yes"}, secondCookie, ""), http.StatusOK)
	if r := finished(t, secondAwait); r.status != http.StatusCreated || !strings.Contains(r.body, "chosen") {
		t.Fatalf("second await=%d %s", r.status, r.body)
	}
	stillWaiting(t, firstAwait, "answering the second instance")
	nextEvent(t, secondLines, "bravo-question")
	select {
	case line := <-firstLines:
		t.Fatalf("first stream received %s", line)
	case <-time.After(200 * time.Millisecond):
	}

	laterAwait := startAwait(t, secondHost.URL, secondKey, "bravo-later")
	laterID := awaitingID(t, secondDir, "bravo-later")
	nextEvent(t, secondLines, "bravo-later")
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	if r := finished(t, firstAwait); r.status != http.StatusServiceUnavailable {
		t.Fatalf("closed instance's await=%d %s, want 503", r.status, r.body)
	}
	select {
	case <-firstClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("closed instance's stream stayed open")
	}
	stillWaiting(t, laterAwait, "closing the first instance")
	select {
	case <-secondClosed:
		t.Fatal("closing the first instance ended the second's stream")
	default:
	}
	notify(second, secondKey, "bravo-after")
	nextEvent(t, secondLines, "bravo-after")
	mustStatus(t, request(t, second, http.MethodPost, "/api/v1/decisions/"+laterID+"/respond", map[string]string{"option_id": "no"}, secondCookie, ""), http.StatusOK)
	if r := finished(t, laterAwait); r.status != http.StatusCreated {
		t.Fatalf("second await after closing the first=%d %s", r.status, r.body)
	}
}

// A new title is served through a handler obtained before the change, and only
// by the instance that was renamed.
func TestSetServerTitleSwapsOneInstanceUnderLoad(t *testing.T) {
	open, _ := prebuiltServer(t)
	first := mustOpen(t, open, instanceConfig(filepath.Join(t.TempDir(), "a"), firstPassword, "Alpha", ""))
	second := mustOpen(t, open, instanceConfig(filepath.Join(t.TempDir(), "b"), secondPassword, "Bravo", ""))
	cookie := loginWith(t, first, firstPassword)
	held := first.Handler()
	read := func(h http.Handler) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/appearance", nil))
		if w.Code != http.StatusOK {
			t.Errorf("appearance status=%d", w.Code)
		}
		return w.Body.String()
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					read(held)
				}
			}
		}()
	}
	for i := range 50 {
		first.SetServerTitle(fmt.Sprintf("Renamed-%d", i))
	}
	close(stop)
	wg.Wait()

	if body := read(held); !strings.Contains(body, "Renamed-49") {
		t.Errorf("held handler still serves the old title: %s", body)
	}
	if body := read(second.Handler()); !strings.Contains(body, "Bravo") {
		t.Errorf("other instance's title changed: %s", body)
	}
	// Sessions survive a rename.
	mustStatus(t, request(t, first, http.MethodGet, "/api/v1/feed", nil, cookie, ""), http.StatusOK)
}

// Each runtime's title reaches the mobile app: in the pairing code, the pairing
// answer and the device summary, before and after a rename.
func TestPairingAndDeviceSummaryCarryTheRuntimeTitle(t *testing.T) {
	open, _ := prebuiltServer(t)
	first := mustOpen(t, open, instanceConfig(filepath.Join(t.TempDir(), "a"), firstPassword, "Alpha", ""))
	second := mustOpen(t, open, instanceConfig(filepath.Join(t.TempDir(), "b"), secondPassword, "Bravo", ""))

	check := func(s *Server, password, want string) {
		t.Helper()
		cookie := loginWith(t, s, password)
		pairing := decode[struct {
			Code  string `json:"code"`
			Title string `json:"server_title"`
		}](t, mustStatus(t, request(t, s, http.MethodPost, "/api/v1/admin/devices/pairings", map[string]string{"password": password}, cookie, ""), http.StatusCreated))
		type answer struct {
			Token  string `json:"token"`
			Server struct {
				Title string `json:"title"`
			} `json:"server"`
		}
		paired := decode[answer](t, mustStatus(t, request(t, s, http.MethodPost, "/api/v1/devices/pair", map[string]string{"code": pairing.Code, "platform": "android"}, nil, ""), http.StatusCreated))
		me := decode[answer](t, mustStatus(t, request(t, s, http.MethodGet, "/api/v1/devices/me", nil, nil, paired.Token), http.StatusOK))
		for where, got := range map[string]string{"pairing": pairing.Title, "pair": paired.Server.Title, "devices/me": me.Server.Title} {
			if got != want {
				t.Errorf("%s title=%q, want %q", where, got, want)
			}
		}
	}
	check(first, firstPassword, "Alpha")
	check(second, secondPassword, "Bravo")
	first.SetServerTitle("Charlie")
	check(first, firstPassword, "Charlie")
	check(second, secondPassword, "Bravo")
}

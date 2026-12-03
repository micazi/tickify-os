package app

import (
	"net/http"
	"path/filepath"
	"reflect"
	"testing"
)

func createTickerWithTypes(t *testing.T, s *Server, cookie *http.Cookie, name string, types []string) (Ticker, string) {
	t.Helper()
	w := request(t, s, http.MethodPost, "/api/v1/tickers", map[string]any{"name": name, "allowed_types": types}, cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("create Ticker status=%d body=%s", w.Code, w.Body.String())
	}
	result := decode[struct {
		Ticker
		Key string `json:"key"`
	}](t, w)
	if result.ID == "" || result.Key == "" || !reflect.DeepEqual(result.AllowedTypes, types) {
		t.Fatalf("created Ticker=%+v", result)
	}
	return result.Ticker, result.Key
}

func TestTickerTypePermissionsEnforcedAndPersistent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	cookie := login(t, s)
	_, notifyKey := createTickerWithTypes(t, s, cookie, "Alerts", []string{"notification"})
	_, progressKey := createTickerWithTypes(t, s, cookie, "Jobs", []string{"progress"})
	_, decisionKey := createTickerWithTypes(t, s, cookie, "Approvals", []string{"decision"})
	checks := []struct {
		key, path, method string
		body              any
		want              int
	}{
		{notifyKey, "/api/v1/notify", http.MethodPost, map[string]any{"title": "Alert"}, http.StatusCreated},
		{notifyKey, "/api/v1/progress/job", http.MethodPut, map[string]any{"title": "Job", "progress_type": "percentage", "percentage": 10, "sequence": 1}, http.StatusForbidden},
		{notifyKey, "/api/v1/decide", http.MethodPost, decisionBody("notify-key"), http.StatusForbidden},
		{progressKey, "/api/v1/notify", http.MethodPost, map[string]any{"title": "Alert"}, http.StatusForbidden},
		{progressKey, "/api/v1/progress/job", http.MethodPut, map[string]any{"title": "Job", "progress_type": "percentage", "percentage": 10, "sequence": 1}, http.StatusCreated},
		{progressKey, "/api/v1/decide", http.MethodPost, decisionBody("progress-key"), http.StatusForbidden},
		{decisionKey, "/api/v1/notify", http.MethodPost, map[string]any{"title": "Alert"}, http.StatusForbidden},
		{decisionKey, "/api/v1/progress/job", http.MethodPut, map[string]any{"title": "Job", "progress_type": "percentage", "percentage": 10, "sequence": 1}, http.StatusForbidden},
		{decisionKey, "/api/v1/decide", http.MethodPost, decisionBody("decision-key"), http.StatusCreated},
	}
	for _, check := range checks {
		w := request(t, s, check.method, check.path, check.body, nil, check.key)
		if w.Code != check.want {
			t.Fatalf("key=%q path=%s status=%d want=%d body=%s", check.key[:16], check.path, w.Code, check.want, w.Body.String())
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted := newTestServer(t, dir)
	w := request(t, restarted, http.MethodGet, "/api/v1/tickers", nil, login(t, restarted), "")
	list := decode[struct {
		Tickers []Ticker `json:"tickers"`
	}](t, w)
	if len(list.Tickers) != 3 {
		t.Fatalf("Ticker list=%+v", list.Tickers)
	}
	for _, ticker := range list.Tickers {
		if len(ticker.AllowedTypes) != 1 {
			t.Fatalf("permissions lost on restart: %+v", ticker)
		}
	}
	w = request(t, restarted, http.MethodPost, "/api/v1/decide", decisionBody("still-forbidden"), nil, notifyKey)
	if w.Code != http.StatusForbidden {
		t.Fatalf("permission lost after restart: %d %s", w.Code, w.Body.String())
	}
}

func TestTickerTypeDefaultsAndValidation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	w := request(t, s, http.MethodPost, "/api/v1/tickers", map[string]any{"name": "Default"}, cookie, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("default create=%d %s", w.Code, w.Body.String())
	}
	defaultTicker := decode[struct{ Ticker }](t, w).Ticker
	if !reflect.DeepEqual(defaultTicker.AllowedTypes, []string{"notification", "progress", "decision"}) {
		t.Fatalf("default permissions=%+v", defaultTicker.AllowedTypes)
	}
	for _, types := range [][]string{{}, {"unknown"}, {"notification", "notification"}} {
		w := request(t, s, http.MethodPost, "/api/v1/tickers", map[string]any{"name": "Invalid", "allowed_types": types}, cookie, "")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid types=%v status=%d body=%s", types, w.Code, w.Body.String())
		}
	}
	w = request(t, s, http.MethodPost, "/api/v1/tickers", map[string]any{"name": "Invalid", "allowed_types": nil}, cookie, "")
	if w.Code != http.StatusBadRequest && w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("null permissions status=%d body=%s", w.Code, w.Body.String())
	}
	if w := request(t, s, http.MethodPost, "/api/v1/notify", map[string]any{"title": "Okay"}, nil, "bad-key"); w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid key status=%d", w.Code)
	}
}

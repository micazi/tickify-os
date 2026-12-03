package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func loginWithAgent(t *testing.T, s *Server, agent string) *http.Cookie {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/session", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", agent)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return sessionCookieFrom(t, w)
}

type sessionListView struct {
	Sessions []struct {
		UserAgent string `json:"user_agent"`
		CreatedAt string `json:"created_at"`
		ExpiresAt string `json:"expires_at"`
		Current   bool   `json:"current"`
	} `json:"sessions"`
}

func TestTrackedSessionsListRestartRevokeAndLogout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	first := loginWithAgent(t, s, "Browser A")
	second := loginWithAgent(t, s, "Browser B")
	if first.Value == second.Value {
		t.Fatal("different logins must have unique credentials")
	}
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, nil); w.Code != 401 {
		t.Fatalf("unauthorized list: %d", w.Code)
	}
	w := accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, first)
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	list := decode[sessionListView](t, w)
	if len(list.Sessions) != 2 {
		t.Fatalf("sessions: %+v", list)
	}
	current := 0
	for _, session := range list.Sessions {
		if session.Current {
			current++
			if session.UserAgent != "Browser A" {
				t.Fatal("wrong current session")
			}
		}
		if _, err := time.Parse(time.RFC3339, session.CreatedAt); err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339, session.ExpiresAt); err != nil {
			t.Fatal(err)
		}
	}
	if current != 1 {
		t.Fatalf("current sessions: %d", current)
	}
	if strings.Contains(w.Body.String(), first.Value) || strings.Contains(w.Body.String(), second.Value) {
		t.Fatal("session listing exposed credentials")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = newTestServer(t, dir)
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, first); w.Code != 200 {
		t.Fatalf("session lost after restart: %d", w.Code)
	}
	revoked := accountRequest(t, s, http.MethodPost, "/api/v1/admin/sessions/revoke-others", nil, first)
	if revoked.Code != 200 {
		t.Fatalf("revoke others: %d %s", revoked.Code, revoked.Body.String())
	}
	if values := revoked.Header().Values("Set-Cookie"); len(values) != 0 {
		t.Fatalf("preserving current session must not emit a replacement cookie: %v", values)
	}
	// Revoking other sessions must preserve the current browser's session.
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, second); w.Code != 401 {
		t.Fatalf("other session survived: %d", w.Code)
	}
	list = decode[sessionListView](t, accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, first))
	if len(list.Sessions) != 1 || !list.Sessions[0].Current {
		t.Fatalf("remaining sessions: %+v", list)
	}
	if w := accountRequest(t, s, http.MethodPost, "/api/v1/session/logout", nil, first); w.Code != 200 {
		t.Fatalf("logout: %d", w.Code)
	}
	if w := accountRequest(t, s, http.MethodGet, "/api/v1/feed", nil, first); w.Code != 401 {
		t.Fatalf("logged out credential reusable: %d", w.Code)
	}
}

func TestTrackedSessionsExcludeExpiredAndInvalidatedCredentials(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	expired := login(t, s)
	if _, err := s.store.DB().Exec(`UPDATE admin_sessions SET expires_at=?`, time.Now().Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	current := login(t, s)
	if s.validSession(expired.Value) || s.validSession(current.Value+"x") {
		t.Fatal("invalid credential accepted")
	}
	list := decode[sessionListView](t, accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, current))
	if len(list.Sessions) != 1 || !list.Sessions[0].Current {
		t.Fatalf("expired session listed: %+v", list)
	}
	if err := s.useCases.Admin.BumpSessionVersion(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.validSession(current.Value) {
		t.Fatal("version-invalidated session accepted")
	}
	renewed := login(t, s)
	list = decode[sessionListView](t, accountRequest(t, s, http.MethodGet, "/api/v1/admin/sessions", nil, renewed))
	if len(list.Sessions) != 1 {
		t.Fatalf("invalidated session listed: %+v", list)
	}
}

func TestTrackedSessionsRejectLegacyAndUnregisteredCookies(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	version, err := s.useCases.Admin.SessionVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	legacy := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10) + "." + strconv.FormatInt(version, 10)
	mac := hmac.New(sha256.New, []byte("test-secret-key-with-at-least-32-bytes"))
	_, _ = mac.Write([]byte(legacy))
	legacyCookie := base64.RawURLEncoding.EncodeToString([]byte(legacy + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))))
	if s.validSession(legacyCookie) {
		t.Fatal("untracked legacy cookie accepted")
	}
	cookie := loginWithAgent(t, s, "Browser A")
	var storedHash string
	if err := s.store.DB().QueryRow(`SELECT token_hash FROM admin_sessions`).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash == cookie.Value || storedHash != entities.SessionHash(cookie.Value) {
		t.Fatal("session credential not hashed")
	}
	if _, err := s.store.DB().Exec(`DELETE FROM admin_sessions`); err != nil {
		t.Fatal(err)
	}
	if s.validSession(cookie.Value) {
		t.Fatal("correctly signed but unregistered cookie accepted")
	}
}

func TestTrackedSessionRevocationStopsExistingFeedStreams(t *testing.T) {
	for _, action := range []string{"logout", "revoke-others", "version-change"} {
		t.Run(action, func(t *testing.T) {
			s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
			current, other := login(t, s), login(t, s)
			httpServer := httptest.NewServer(s.Handler())
			defer httpServer.Close()
			r, err := http.NewRequest(http.MethodGet, httpServer.URL+"/api/v1/stream", nil)
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(other)
			response, err := (&http.Client{Timeout: 3 * time.Second}).Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != 200 {
				t.Fatalf("stream: %d", response.StatusCode)
			}
			switch action {
			case "logout":
				if w := accountRequest(t, s, http.MethodPost, "/api/v1/session/logout", nil, other); w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			case "revoke-others":
				if w := accountRequest(t, s, http.MethodPost, "/api/v1/admin/sessions/revoke-others", nil, current); w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			case "version-change":
				if err := s.useCases.Admin.BumpSessionVersion(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			s.broadcast(entities.Tick{Message: "private notification"})
			body, err := io.ReadAll(response.Body)
			if err != nil {
				t.Fatalf("revoked stream did not close: %v", err)
			}
			if strings.Contains(string(body), "data:") || strings.Contains(string(body), "event:") {
				t.Fatalf("revoked stream leaked data: %s", body)
			}
		})
	}
}

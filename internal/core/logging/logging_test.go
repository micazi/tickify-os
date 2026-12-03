package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func TestParseLevelAndFormat(t *testing.T) {
	levelTests := []struct {
		in      string
		want    Level
		wantErr bool
	}{
		{"", LevelInfo, false},
		{"info", LevelInfo, false},
		{" DEBUG ", LevelDebug, false},
		{"Warn", LevelWarn, false},
		{"ERROR", LevelError, false},
		{"verbose", "", true},
		{"trace", "", true},
	}
	for _, tc := range levelTests {
		got, err := ParseLevel(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseLevel(%q) err = %v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("ParseLevel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	formatTests := []struct {
		in      string
		want    Format
		wantErr bool
	}{
		{"", FormatJSON, false},
		{"json", FormatJSON, false},
		{" TEXT ", FormatText, false},
		{"xml", "", true},
	}
	for _, tc := range formatTests {
		got, err := ParseFormat(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseFormat(%q) err = %v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("ParseFormat(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLoggerSchemaCategoriesAndLevels(t *testing.T) {
	var buf bytes.Buffer
	l := New(Config{
		Level:  LevelInfo,
		Format: FormatJSON,
		Output: &buf,
	})

	l.Debug(CategoryHTTP, "suppressed debug", slog.String("path", "/healthz"))
	l.Info(CategoryLifecycle, "server started", slog.String("addr", "127.0.0.1:8080"))
	l.Warn(CategorySecurity, "origin rejected", slog.String("method", "POST"))
	l.Error(CategoryWatchdog, "expire failed", slog.String("operation", "decisions"))
	l.For(CategoryPersistence).Info("db ready", slog.Int("version", 1))

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d log lines, want 4:\n%s", len(lines), buf.String())
	}

	wantCategories := []string{"lifecycle", "security", "watchdog", "persistence"}
	wantLevels := []string{"INFO", "WARN", "ERROR", "INFO"}
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d invalid JSON: %v\n%s", i, err, line)
		}
		for _, field := range []string{"time", "level", "msg", "category"} {
			if _, ok := rec[field]; !ok {
				t.Fatalf("line %d missing %q: %v", i, field, rec)
			}
		}
		if rec["category"] != wantCategories[i] {
			t.Fatalf("line %d category = %v, want %q", i, rec["category"], wantCategories[i])
		}
		if rec["level"] != wantLevels[i] {
			t.Fatalf("line %d level = %v, want %q", i, rec["level"], wantLevels[i])
		}
	}
}

func TestLoggerTextFormatAndNopSafety(t *testing.T) {
	var buf bytes.Buffer
	l := New(Config{
		Level:  LevelDebug,
		Format: FormatText,
		Output: &buf,
	})
	l.Debug(CategoryHTTP, "sse connected", slog.String("path", "/api/v1/stream"))
	out := buf.String()
	if !strings.Contains(out, "category=http") || !strings.Contains(out, "level=DEBUG") || !strings.Contains(out, "sse connected") {
		t.Fatalf("unexpected text output: %q", out)
	}

	nop := NewNop()
	nop.Info(CategoryLifecycle, "ignored")
	var nilLogger *Logger
	nilLogger.Info(CategoryLifecycle, "ignored")
	nilLogger.For(CategorySecurity).Warn("ignored")
	l.Log(context.Background(), LevelInfo, CategoryLifecycle, "ctx log")
}

func TestLoggerSecretRedaction(t *testing.T) {
	const (
		adminPass    = "super-secret-admin-pass-123"
		secretKey    = "0123456789abcdef0123456789abcdef"
		rawBearer    = "tk_live_1234567890abcdef"
		sessionToken = "sess_abcdef9876543210"
		totpURI      = "otpauth://totp/Tickify:admin?secret=JBSWY3DPEHPK3PXP&issuer=Tickify"
	)

	var buf bytes.Buffer
	l := New(Config{
		Level:        LevelDebug,
		Format:       FormatJSON,
		Output:       &buf,
		RedactValues: []string{"", adminPass, secretKey},
	})

	l.Warn(
		CategorySecurity,
		"auth failed with Bearer "+rawBearer+" and "+adminPass+" cookie tickify_session="+sessionToken+" uri "+totpURI,
		slog.String("password", "raw-pw"),
		slog.String("current_password", "cur-pw"),
		slog.String("new_password", "new-pw"),
		slog.String("admin_password", adminPass),
		slog.String("secret", "s1"),
		slog.String("secret_key", secretKey),
		slog.String("token", "tok-1"),
		slog.String("session_token", "tok-2"),
		slog.String("cookie", "tickify_session="+sessionToken),
		slog.String("set_cookie", "tickify_session="+sessionToken),
		slog.String("authorization", "Bearer "+rawBearer),
		slog.String("ticker_key", rawBearer),
		slog.String("api_key", rawBearer),
		slog.String("recovery_code", "RC-1234"),
		slog.String("recovery_codes", "RC-1234,RC-5678"),
		slog.String("totp", "123456"),
		slog.String("totp_secret", "JBSWY3DPEHPK3PXP"),
		slog.String("password_hash", "$argon2id$..."),
		slog.String("key_digest", "deadbeef"),
		slog.String("credential", "cred"),
		slog.Any("err", errors.New("bad secret "+secretKey+" with Bearer "+rawBearer)),
		slog.Group("nested",
			slog.String("token", "nested-tok"),
			slog.String("key_prefix", "tk_live_"),
			slog.String("ticker_id", "tkr-1"),
		),
		slog.Group("credentials",
			slog.String("user", "admin"),
		),
		slog.String("username", "admin"),
		slog.Int64("session_version", 3),
		slog.String("key_prefix", "tk_live_"),
		slog.Bool("secure_cookies", false),
	)

	out := buf.String()
	for _, forbidden := range []string{
		adminPass, secretKey, rawBearer, sessionToken, "JBSWY3DPEHPK3PXP",
		"raw-pw", "cur-pw", "new-pw", "tok-1", "tok-2", "RC-1234", "$argon2id$", "deadbeef", "nested-tok",
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("log output leaked sensitive value %q:\n%s", forbidden, out)
		}
	}

	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if rec["username"] != "admin" {
		t.Fatalf("benign field username was altered: %v", rec["username"])
	}
	if rec["key_prefix"] != "tk_live_" {
		t.Fatalf("benign field key_prefix was altered: %v", rec["key_prefix"])
	}
	if rec["secure_cookies"] != false {
		t.Fatalf("benign field secure_cookies was altered: %v", rec["secure_cookies"])
	}
	if rec["credentials"] != RedactedValue {
		t.Fatalf("sensitive group credentials = %v, want %q", rec["credentials"], RedactedValue)
	}
	nested, ok := rec["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested group missing or wrong type: %T", rec["nested"])
	}
	if nested["token"] != RedactedValue || nested["key_prefix"] != "tk_live_" || nested["ticker_id"] != "tkr-1" {
		t.Fatalf("unexpected nested group redaction: %v", nested)
	}
}

func TestLoggerConcurrentSafe(t *testing.T) {
	var buf safeBuffer
	l := New(Config{
		Level:        LevelInfo,
		Format:       FormatJSON,
		Output:       &buf,
		RedactValues: []string{"concurrent-secret-value"},
	})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			l.Info(CategoryHTTP, "concurrent", slog.Int("worker", id), slog.String("password", "concurrent-secret-value"))
		}(i)
	}
	wg.Wait()
	if strings.Contains(buf.String(), "concurrent-secret-value") {
		t.Fatalf("concurrent logs leaked secret")
	}
}

func TestRedactsDeviceTokensAndPairingCodesPreservingPrefix(t *testing.T) {
	var buf bytes.Buffer
	l := New(Config{Level: LevelInfo, Format: FormatJSON, Output: &buf})
	fullToken := "tkd_0123456789abcdef0123456789abcdef"
	code := "ABCD-EFGH-JKMN-PQRS"
	uri := "tickify://pair?v=1&url=https%3A%2F%2Ftickify.example&code=" + code

	l.Info(CategorySecurity, "device paired",
		slog.String("token_prefix", "tkd_01234567"),
		slog.String("device_key", fullToken),
		slog.String("pairing_code", code),
		slog.String("pairing_uri", uri),
		slog.String("code_hash", "abc123"),
		slog.String("token_hash", "def456"),
		slog.String("note", "keep-safe-card-keys uri="+uri+" code="+code+" tok="+fullToken),
	)

	out := buf.String()
	for _, secret := range []string{fullToken, code, "tickify.example", "abc123", "def456"} {
		if strings.Contains(out, secret) {
			t.Fatalf("log output leaked %q:\n%s", secret, out)
		}
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rec); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if rec["token_prefix"] != "tkd_01234567" {
		t.Fatalf("token_prefix = %v, want tkd_01234567", rec["token_prefix"])
	}
	if !strings.Contains(rec["note"].(string), "keep-safe-card-keys") {
		t.Fatalf("benign hyphenated lowercase prose was altered: %v", rec["note"])
	}
}

type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

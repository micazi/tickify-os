package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func setValidEnvironment(t *testing.T) string {
	t.Helper()
	dataDir := filepath.Join(t.TempDir(), "data")
	t.Setenv("HOST", "127.0.0.1")
	t.Setenv("PORT", "8080")
	t.Setenv("ENABLE_EMBEDDED_DASHBOARD", "")
	t.Setenv("EXTERNAL_DASHBOARD_URL", "")
	t.Setenv("DATA_DIR", dataDir)
	t.Setenv("ADMIN_USER", "admin")
	t.Setenv("ADMIN_PASSWORD", "test-password")
	t.Setenv("SECRET_KEY", "test-secret-key-with-at-least-32-bytes")
	t.Setenv("SERVER_TITLE", "")
	t.Setenv("IS_REVERSE_PROXIED", "")
	t.Setenv("RATE_LIMIT_ADMIN_LOGIN", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("LOG_FORMAT", "")
	return dataDir
}

func TestLoadConfig(t *testing.T) {
	dataDir := setValidEnvironment(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 8080 || !cfg.EnableEmbeddedDashboard || cfg.ExternalDashboardURL != "" || cfg.DataDir != dataDir || cfg.AdminUser != "admin" || cfg.AdminPassword != "test-password" || cfg.SecretKey == "" || cfg.ServerTitle != "" || cfg.IsReverseProxied || !cfg.RateLimitAdminLogin || cfg.LogLevel != "info" || cfg.LogFormat != "json" {
		t.Fatalf("Load() = %+v, want 127.0.0.1:8080 with data dir %q", cfg, dataDir)
	}
}

func TestLoadConfigRejectsInvalidEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   string
		wantErr string
	}{
		{"missing host", "HOST", "", "HOST is required"},
		{"missing port", "PORT", "", "PORT is required"},
		{"nonnumeric port", "PORT", "abc", "PORT must be a number"},
		{"zero port", "PORT", "0", "PORT must be a number"},
		{"negative port", "PORT", "-1", "PORT must be a number"},
		{"port above range", "PORT", "65536", "PORT must be a number"},
		{"invalid dashboard toggle", "ENABLE_EMBEDDED_DASHBOARD", "maybe", "ENABLE_EMBEDDED_DASHBOARD must be true or false"},
		{"missing external URL", "EXTERNAL_DASHBOARD_URL", "", "EXTERNAL_DASHBOARD_URL is required"},
		{"relative public URL", "EXTERNAL_DASHBOARD_URL", "/tickify", "EXTERNAL_DASHBOARD_URL must be an http(s) origin"},
		{"public URL path", "EXTERNAL_DASHBOARD_URL", "https://example.com/tickify", "EXTERNAL_DASHBOARD_URL must be an http(s) origin"},
		{"public URL query", "EXTERNAL_DASHBOARD_URL", "https://example.com/?key=1", "EXTERNAL_DASHBOARD_URL must be an http(s) origin"},
		{"public URL credentials", "EXTERNAL_DASHBOARD_URL", "https://user:pass@example.com", "EXTERNAL_DASHBOARD_URL must be an http(s) origin"},
		{"non-ASCII public URL", "EXTERNAL_DASHBOARD_URL", "https://bücher.example", "canonical browser origin"},
		{"abbreviated IPv4 public URL", "EXTERNAL_DASHBOARD_URL", "http://127.1", "canonical browser origin"},
		{"bracketed hostname", "EXTERNAL_DASHBOARD_URL", "https://[example.com]", "canonical browser origin"},
		{"missing data dir", "DATA_DIR", "", "DATA_DIR is required"},
		{"missing admin user", "ADMIN_USER", "", "ADMIN_USER is required"},
		{"missing admin password", "ADMIN_PASSWORD", "", "ADMIN_PASSWORD is required"},
		{"missing secret key", "SECRET_KEY", "", "SECRET_KEY is required"},
		{"short secret key", "SECRET_KEY", "short", "SECRET_KEY must be at least 32 characters"},
		{"invalid reverse proxied setting", "IS_REVERSE_PROXIED", "maybe", "IS_REVERSE_PROXIED must be true or false"},
		{"invalid admin login rate limit", "RATE_LIMIT_ADMIN_LOGIN", "maybe", "RATE_LIMIT_ADMIN_LOGIN must be true or false"},
		{"server title too long", "SERVER_TITLE", strings.Repeat("a", 101), "SERVER_TITLE must be at most 100 characters without control characters"},
		{"server title control newline", "SERVER_TITLE", "Home\nLab", "SERVER_TITLE must be at most 100 characters without control characters"},
		{"server title control esc", "SERVER_TITLE", "Home\x1bLab", "SERVER_TITLE must be at most 100 characters without control characters"},
		{"invalid log level", "LOG_LEVEL", "verbose", "LOG_LEVEL must be one of debug, info, warn, error"},
		{"invalid log format", "LOG_FORMAT", "xml", "LOG_FORMAT must be one of json, text"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setValidEnvironment(t)
			if tt.key == "EXTERNAL_DASHBOARD_URL" {
				t.Setenv("ENABLE_EMBEDDED_DASHBOARD", "false")
			}
			t.Setenv(tt.key, tt.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadConfigExternalDashboard(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("ENABLE_EMBEDDED_DASHBOARD", "false")
	t.Setenv("EXTERNAL_DASHBOARD_URL", "https://dashboard.example.com/")
	cfg, err := Load()
	if err != nil || cfg.EnableEmbeddedDashboard || cfg.ExternalDashboardURL != "https://dashboard.example.com" {
		t.Fatalf("external dashboard settings were not loaded: %v", err)
	}
}

func TestLoadConfigLoggingOptions(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("LOG_LEVEL", " DEBUG ")
	t.Setenv("LOG_FORMAT", " TEXT ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LogLevel != "debug" || cfg.LogFormat != "text" {
		t.Fatalf("Load() logging = (%q, %q), want (debug, text)", cfg.LogLevel, cfg.LogFormat)
	}
}

func TestLoadConfigReverseProxied(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("IS_REVERSE_PROXIED", "true")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.IsReverseProxied {
		t.Fatal("Load() IsReverseProxied = false, want true")
	}
}

func TestLoadConfigServerTitle(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("SERVER_TITLE", "  Home Lab 🔔  ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.ServerTitle != "Home Lab 🔔" {
		t.Fatalf("Load() ServerTitle = %q, want %q", cfg.ServerTitle, "Home Lab 🔔")
	}
}

func TestLoadConfigRateLimitAdminLogin(t *testing.T) {
	setValidEnvironment(t)
	t.Setenv("RATE_LIMIT_ADMIN_LOGIN", "false")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.RateLimitAdminLogin {
		t.Fatal("Load() RateLimitAdminLogin = true, want false")
	}

	t.Setenv("RATE_LIMIT_ADMIN_LOGIN", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.RateLimitAdminLogin {
		t.Fatal("Load() RateLimitAdminLogin = false, want true")
	}
}

func TestVersion(t *testing.T) {
	original := AppVersion
	t.Cleanup(func() { AppVersion = original })

	AppVersion = ""
	if got := Version(); got != "dev" {
		t.Fatalf("Version() = %q, want %q", got, "dev")
	}

	AppVersion = "  1.0.0+261201  "
	if got := Version(); got != "1.0.0+261201" {
		t.Fatalf("Version() = %q, want %q", got, "1.0.0+261201")
	}
}

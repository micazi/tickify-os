package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Config holds the runtime environment configuration for Tickify.
type Config struct {
	Host                    string
	Port                    int
	EnableEmbeddedDashboard bool
	ExternalDashboardURL    string
	DataDir                 string
	AdminUser               string
	AdminPassword           string
	SecretKey               string
	ServerTitle             string
	IsReverseProxied        bool
	RateLimitAdminLogin     bool
	LogLevel                string
	LogFormat               string
	// PushRelayURL is the opt-in push relay base URL. Empty means the default.
	PushRelayURL string
}

// Load reads and validates runtime configuration from environment variables.
func Load() (Config, error) {
	var cfg Config
	for _, name := range []string{"HOST", "PORT", "DATA_DIR", "ADMIN_USER", "ADMIN_PASSWORD", "SECRET_KEY"} {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			return cfg, fmt.Errorf("%s is required", name)
		}
	}

	cfg.Host = strings.TrimSpace(os.Getenv("HOST"))
	port, err := strconv.Atoi(os.Getenv("PORT"))
	if err != nil || port < 1 || port > 65535 {
		return cfg, errors.New("PORT must be a number from 1 to 65535")
	}
	cfg.Port = port
	cfg.EnableEmbeddedDashboard, err = readBool("ENABLE_EMBEDDED_DASHBOARD", true)
	if err != nil {
		return cfg, err
	}
	if !cfg.EnableEmbeddedDashboard {
		cfg.ExternalDashboardURL, err = ParseDashboardOrigin(strings.TrimSpace(os.Getenv("EXTERNAL_DASHBOARD_URL")))
		if err != nil {
			return cfg, err
		}
	}
	cfg.DataDir = os.Getenv("DATA_DIR")
	cfg.AdminUser = os.Getenv("ADMIN_USER")
	cfg.AdminPassword = os.Getenv("ADMIN_PASSWORD")
	cfg.SecretKey = os.Getenv("SECRET_KEY")
	if len(cfg.SecretKey) < 32 {
		return cfg, errors.New("SECRET_KEY must be at least 32 characters")
	}
	cfg.IsReverseProxied, err = readBool("IS_REVERSE_PROXIED", false)
	if err != nil {
		return cfg, err
	}
	cfg.RateLimitAdminLogin, err = readBool("RATE_LIMIT_ADMIN_LOGIN", true)
	if err != nil {
		return cfg, err
	}
	cfg.ServerTitle, err = readServerTitle("SERVER_TITLE")
	if err != nil {
		return cfg, err
	}
	cfg.LogLevel, err = readLogLevel("LOG_LEVEL")
	if err != nil {
		return cfg, err
	}
	cfg.LogFormat, err = readLogFormat("LOG_FORMAT")
	if err != nil {
		return cfg, err
	}
	cfg.PushRelayURL, err = ParsePushRelayURL(strings.TrimSpace(os.Getenv("PUSH_RELAY_URL")))
	return cfg, err
}

// ParsePushRelayURL validates PUSH_RELAY_URL: an https origin, or http only for
// loopback (local relay testing). Empty keeps the default relay.
func ParsePushRelayURL(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", errors.New("PUSH_RELAY_URL must be an origin such as https://relay.example.com")
	}
	host := u.Hostname()
	loopback := host == "localhost"
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		loopback = true
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("PUSH_RELAY_URL must use https (http is allowed only for localhost)")
	}
	return u.Scheme + "://" + u.Host, nil
}

func readServerTitle(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", nil
	}
	if utf8.RuneCountInString(value) > 100 {
		return "", fmt.Errorf("%s must be at most 100 characters without control characters", name)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%s must be at most 100 characters without control characters", name)
		}
	}
	return value, nil
}

func readLogLevel(name string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch value {
	case "", "info":
		return "info", nil
	case "debug", "warn", "error":
		return value, nil
	default:
		return "", fmt.Errorf("%s must be one of debug, info, warn, error", name)
	}
}

func readLogFormat(name string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch value {
	case "", "json":
		return "json", nil
	case "text":
		return "text", nil
	default:
		return "", fmt.Errorf("%s must be one of json, text", name)
	}
}

func readBool(name string, fallback bool) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	if value != "true" && value != "false" {
		return false, fmt.Errorf("%s must be true or false", name)
	}
	return value == "true", nil
}

// ParseDashboardOrigin validates and normalizes an external dashboard origin.
func ParseDashboardOrigin(value string) (string, error) {
	if value == "" {
		return "", errors.New("EXTERNAL_DASHBOARD_URL is required when ENABLE_EMBEDDED_DASHBOARD is false")
	}
	origin, ok := ParseHTTPOrigin(value)
	if !ok {
		return "", errors.New("EXTERNAL_DASHBOARD_URL must be an http(s) origin without path, credentials, query, or fragment. Use the canonical browser origin with an ASCII hostname")
	}
	return origin, nil
}

var (
	asciiHostname    = regexp.MustCompile(`^[a-z0-9_.-]+$`)
	ipv4NumberSuffix = regexp.MustCompile(`(?:^|\.)(?:[0-9]+|0x[0-9a-f]*)\.?$`)
)

// ParseHTTPOrigin validates and normalizes an http(s) origin.
func ParseHTTPOrigin(value string) (string, bool) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || (u.Path != "" && u.EscapedPath() != "/") ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
		return "", false
	}

	host := strings.ToLower(u.Hostname())
	if strings.HasPrefix(u.Host, "[") {
		ip := net.ParseIP(host)
		if ip == nil || !strings.Contains(host, ":") {
			return "", false
		}
		host = ip.String()
		if v4 := ip.To4(); v4 != nil {
			host = fmt.Sprintf("::ffff:%x:%x", uint16(v4[0])<<8|uint16(v4[1]), uint16(v4[2])<<8|uint16(v4[3]))
		}
	} else if !asciiHostname.MatchString(host) || (ipv4NumberSuffix.MatchString(host) && net.ParseIP(host) == nil) {
		return "", false
	}
	port := u.Port()
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", false
		}
		if (u.Scheme == "https" && number == 443) || (u.Scheme == "http" && number == 80) {
			port = ""
		} else {
			port = strconv.Itoa(number)
		}
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, true
}

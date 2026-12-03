package config

import "strings"

// AppVersion holds the build-time application version injected via -ldflags.
var AppVersion = "dev"

// Version returns the resolved application version, defaulting to "dev".
func Version() string {
	if v := strings.TrimSpace(AppVersion); v != "" {
		return v
	}
	return "dev"
}

package entities

import (
	"encoding/hex"
	"math"
	"time"
)

// AdminAccount represents the stored administrator account and security state.
type AdminAccount struct {
	Username       string
	PasswordHash   string
	SessionVersion int64
	TOTPSecret     string
	PendingSecret  string
	PendingExpires int64
	TOTPLastStep   int64
	Language       string
	ThemeMode      string
	TimeZone       string
}

// AccountSummary is the domain summary of the administrator account.
type AccountSummary struct {
	Username               string
	Language               string
	ThemeMode              string
	TimeZone               string
	TOTPEnabled            bool
	RecoveryCodesRemaining int
}

// SessionToken represents a newly issued signed session token.
type SessionToken struct {
	Value   string
	Expires time.Time
}

// AdminSession represents an active tracked administrator session.
type AdminSession struct {
	UserAgent string
	CreatedAt string
	ExpiresAt string
	Current   bool
}

// LoginResult reports the outcome of a login attempt.
type LoginResult struct {
	Authenticated bool
	Requires2FA   bool
	Token         SessionToken
}

// SetupTOTPResult holds the secret and otpauth URI for 2FA setup.
type SetupTOTPResult struct {
	Secret string
	URI    string
}

// AdminPrincipal identifies an authenticated dashboard operator.
type AdminPrincipal struct {
	Username  string
	TimeZone  string
	TokenHash string
}

// Appearance describes the public branding settings.
type Appearance struct {
	LightPrimary string
	DarkPrimary  string
	LightContent string
	DarkContent  string
	LightLogo    bool
	DarkLogo     bool
	Version      int64
}

// SessionHash hashes a raw session cookie value for database storage/lookup.
func SessionHash(value string) string {
	return SHA256Hex(value)
}

// ValidLogoMode reports whether mode is "light" or "dark".
func ValidLogoMode(mode string) bool {
	return mode == "light" || mode == "dark"
}

// ReadableContentColor selects dark or white foreground hex for a 6-digit hex background color.
func ReadableContentColor(hexColor string) string {
	rgb, err := hex.DecodeString(hexColor[1:])
	if err != nil || len(rgb) != 3 {
		return "#FFFFFF"
	}
	linear := func(c byte) float64 {
		v := float64(c) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	lum := 0.2126*linear(rgb[0]) + 0.7152*linear(rgb[1]) + 0.0722*linear(rgb[2])
	if lum > 0.179 {
		return "#062319"
	}
	return "#FFFFFF"
}

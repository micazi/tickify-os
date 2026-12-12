package entities

import "strings"

// DevicePlatform identifies a paired mobile client platform.
type DevicePlatform string

const (
	DevicePlatformIOS     DevicePlatform = "ios"
	DevicePlatformAndroid DevicePlatform = "android"
	DevicePlatformUnknown DevicePlatform = "unknown"
)

// ValidDevicePlatform reports whether p is a supported device platform.
func ValidDevicePlatform(p DevicePlatform) bool {
	return p == DevicePlatformIOS || p == DevicePlatformAndroid || p == DevicePlatformUnknown
}

// NormalizeDevicePlatform trims and lowercases raw, returning DevicePlatformUnknown when empty.
func NormalizeDevicePlatform(raw string) (DevicePlatform, bool) {
	p := DevicePlatform(strings.ToLower(strings.TrimSpace(raw)))
	if p == "" {
		return DevicePlatformUnknown, true
	}
	return p, ValidDevicePlatform(p)
}

// ConnectedDevice represents a paired mobile app client.
type ConnectedDevice struct {
	ID              string
	Name            string
	Platform        DevicePlatform
	PlatformVersion string
	AppVersion      string
	TokenPrefix     string
	CreatedAt       string
	LastSeenAt      string
	LastSeenUnix    int64
	EncPublicKey    string // base64url X25519 public key; empty for apps without E2EE
	PushToken       string
	PushEnv         PushEnv
	PushStatus      DevicePushStatus
}

// PairingStatus reports the lifecycle state of a one-time pairing code.
type PairingStatus string

const (
	PairingStatusPending PairingStatus = "pending"
	PairingStatusPaired  PairingStatus = "paired"
	PairingStatusExpired PairingStatus = "expired"
)

// DevicePairing represents a stored one-time pairing grant.
type DevicePairing struct {
	ID         string
	CodeHash   string
	CreatedAt  int64
	ExpiresAt  int64
	ConsumedAt *int64
	Device     *ConnectedDevice
}

// CreatedPairing is returned once when the administrator generates a pairing code.
type CreatedPairing struct {
	ID               string
	Code             string
	ExpiresAt        string
	ExpiresInSeconds int64
}

// PairingStatusView is returned when polling a pairing code's status.
type PairingStatusView struct {
	ID        string
	Status    PairingStatus
	ExpiresAt string
	Device    *ConnectedDevice
}

// PairDeviceInput captures metadata submitted by a mobile app redeeming a pairing code.
type PairDeviceInput struct {
	Code            string
	DeviceName      string
	Platform        string
	PlatformVersion string
	AppVersion      string
	EncPublicKey    string
}

// PairedDeviceResult is returned once when a mobile app redeems a pairing code.
type PairedDeviceResult struct {
	Device         ConnectedDevice
	Token          string
	ServerTimeZone string
	ServerSignKey  string // base64url Ed25519 public key; empty when the device paired without E2EE
}

// DeviceSelfSummary is returned to a connected device querying its own status.
type DeviceSelfSummary struct {
	Device         ConnectedDevice
	ServerTimeZone string
	ServerSignKey  string // base64url Ed25519 public key; empty unless the device is encrypted
	Relay          RelaySummary
}

// RelaySummary is what a paired device may know about the server's push relay:
// whether it is set up, the last check, and usage. Never the key.
type RelaySummary struct {
	Configured bool
	Check      RelayCheck
	Used       int64 // this month's usage as of now (see RelayCheck.UsageAt)
	ResetsAt   int64
}

// AuthKind distinguishes web admin cookie sessions from paired device tokens.
type AuthKind string

const (
	AuthKindSession AuthKind = "session"
	AuthKindDevice  AuthKind = "device"
)

// ClientPrincipal identifies an authenticated dashboard operator or paired device.
type ClientPrincipal struct {
	AuthKind   AuthKind
	Username   string
	TimeZone   string
	TokenHash  string
	DeviceID   string
	DeviceName string
	Actor      string
}

// CrockfordAlphabet is the 32-character Crockford Base32 alphabet without ambiguous I/L/O/U.
const CrockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NormalizePairingCode canonicalizes a human-entered or scanned pairing code.
// It strips whitespace and hyphens, uppercases, maps I/L -> 1 and O -> 0, and verifies
// exact 16-character Crockford Base32 length and alphabet membership.
func NormalizePairingCode(raw string) (string, bool) {
	var b strings.Builder
	b.Grow(16)
	for _, r := range strings.TrimSpace(raw) {
		switch r {
		case '-', ' ', '\t', '\r', '\n':
			continue
		}
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		switch r {
		case 'I', 'L':
			r = '1'
		case 'O':
			r = '0'
		}
		if !strings.ContainsRune(CrockfordAlphabet, r) {
			return "", false
		}
		if b.Len() >= 16 {
			return "", false
		}
		b.WriteRune(r)
	}
	if b.Len() != 16 {
		return "", false
	}
	return b.String(), true
}

// FormatPairingCode formats a canonical 16-character code as XXXX-XXXX-XXXX-XXXX.
func FormatPairingCode(canonical string) string {
	if len(canonical) != 16 {
		return canonical
	}
	return canonical[0:4] + "-" + canonical[4:8] + "-" + canonical[8:12] + "-" + canonical[12:16]
}

// PairingCodeHash hashes a canonical 16-character pairing code for database storage/lookup.
func PairingCodeHash(canonical string) string {
	return SHA256Hex(canonical)
}

// DeviceTokenHash hashes a raw device Bearer token for database storage/lookup.
func DeviceTokenHash(raw string) string {
	return SHA256Hex(raw)
}

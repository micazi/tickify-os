package entities

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// PushEnv identifies where a device push token was issued.
type PushEnv string

const (
	PushEnvFCM            PushEnv = "fcm"
	PushEnvAPNsSandbox    PushEnv = "apns-sandbox"
	PushEnvAPNsProduction PushEnv = "apns-production"
)

// ValidPushEnv reports whether env is a supported push environment.
func ValidPushEnv(env PushEnv) bool {
	return env == PushEnvFCM || env == PushEnvAPNsSandbox || env == PushEnvAPNsProduction
}

// PushPlatform maps a push environment to the relay platform name.
func (env PushEnv) PushPlatform() string {
	if env == PushEnvFCM {
		return "android"
	}
	return "ios"
}

// DevicePushStatus records the relay's last verdict for a device's push token.
type DevicePushStatus string

const (
	DevicePushStatusNone        DevicePushStatus = ""
	DevicePushStatusOK          DevicePushStatus = "ok"
	DevicePushStatusUnsupported DevicePushStatus = "unsupported"
)

// DevicePushState summarizes whether a device can receive end-to-end encrypted relay pushes.
type DevicePushState string

const (
	// DevicePushNoKey: the app paired without an encryption key (older app); it never gets relay pushes.
	DevicePushNoKey DevicePushState = "no_key"
	// DevicePushNoToken: encrypted, but the app has not registered a push token yet.
	DevicePushNoToken DevicePushState = "no_token"
	// DevicePushUnsupported: the relay cannot deliver to this platform yet (e.g. APNs not configured).
	DevicePushUnsupported DevicePushState = "unsupported"
	// DevicePushReady: encrypted and has a push token.
	DevicePushReady DevicePushState = "ready"
)

// PushState derives the device's encrypted-push readiness.
func (d ConnectedDevice) PushState() DevicePushState {
	switch {
	case d.EncPublicKey == "":
		return DevicePushNoKey
	case d.PushToken == "":
		return DevicePushNoToken
	case d.PushStatus == DevicePushStatusUnsupported:
		return DevicePushUnsupported
	default:
		return DevicePushReady
	}
}

// Encrypted reports whether the device registered an end-to-end encryption key at pairing.
func (d ConnectedDevice) Encrypted() bool { return d.EncPublicKey != "" }

// DecodeX25519PublicKey validates a base64url (no padding) 32-byte X25519 public key.
func DecodeX25519PublicKey(raw string) ([]byte, bool) {
	raw = strings.TrimSpace(raw)
	key, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, false
	}
	allZero := true
	for _, b := range key {
		if b != 0 {
			allZero = false
			break
		}
	}
	return key, !allZero
}

// PushEvent names the alert rule that produced a push.
type PushEvent string

const (
	PushEventDecisionAwaiting  PushEvent = "decision.awaiting"
	PushEventNotificationNew   PushEvent = "notification.new"
	PushEventProgressCompleted PushEvent = "progress.completed"
	PushEventProgressFailed    PushEvent = "progress.failed"
	PushEventTest              PushEvent = "test"
)

// PushOutboxItem is one queued sealed push for one device.
type PushOutboxItem struct {
	ID            int64
	TickID        string
	Event         PushEvent
	DeviceID      string
	Payload       string // plaintext alert JSON; sealed per device at send time
	Urgent        bool
	CreatedAt     int64
	NextAttemptAt int64
	Attempts      int
}

// PushSettings is the stored relay configuration (secrets still encrypted).
type PushSettings struct {
	InstanceID     string
	SignKeyEnc     string
	RelayKeyEnc    string
	RelayKeyPrefix string
	Check          RelayCheck
}

// RelayCheckStatus is the outcome of the last relay connection test.
type RelayCheckStatus string

const (
	RelayCheckNone        RelayCheckStatus = ""
	RelayCheckOK          RelayCheckStatus = "ok"
	RelayCheckRejected    RelayCheckStatus = "rejected"
	RelayCheckUnreachable RelayCheckStatus = "unreachable"
	RelayCheckRateLimited RelayCheckStatus = "rate_limited"
)

// RelayCheck records the relay's answer to the last ping.
type RelayCheck struct {
	At          int64
	Status      RelayCheckStatus
	Detail      string
	KeyName     string
	Platforms   []string
	Plan        string
	MonthlyCap  *int64
	UsedInMonth int64
	ResetsAt    int64 // unix seconds when UsedInMonth resets; 0 when unknown
}

// RelayUsage is the relay key's plan and this month's usage.
type RelayUsage struct {
	Plan        string
	MonthlyCap  *int64
	UsedInMonth int64
	ResetsAt    int64
}

// UsageAt returns the monthly usage and reset time as of now (unix seconds).
// After the recorded reset has passed, usage is zero until the relay reports
// again, and the reset moves to the first instant of the following UTC month.
func (c RelayCheck) UsageAt(now int64) (used, resetsAt int64) {
	if c.ResetsAt == 0 || now < c.ResetsAt {
		return c.UsedInMonth, c.ResetsAt
	}
	y, m, _ := time.Unix(now, 0).UTC().Date()
	return 0, time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC).Unix()
}

// RelayPingResult is the relay's answer to GET /v1/ping.
type RelayPingResult struct {
	KeyID       string
	KeyName     string
	Platforms   []string
	Plan        string
	MonthlyCap  *int64
	UsedInMonth int64
	ResetsAt    int64
}

// RelayTarget is one sealed push for one device token.
type RelayTarget struct {
	Platform string
	Env      PushEnv
	Token    string
	Sealed   string
}

// RelayPushRequest is a batch of sealed pushes.
type RelayPushRequest struct {
	Targets     []RelayTarget
	Urgent      bool
	CollapseKey string
	TTLSeconds  int
}

// RelayTargetStatus is the relay's per-target verdict.
type RelayTargetStatus string

const (
	RelayTargetSent         RelayTargetStatus = "sent"
	RelayTargetInvalidToken RelayTargetStatus = "invalid_token"
	RelayTargetRetry        RelayTargetStatus = "retry"
	RelayTargetUnsupported  RelayTargetStatus = "unsupported"
)

// RelayTargetResult is the relay's verdict for one target.
type RelayTargetResult struct {
	Status     RelayTargetStatus
	RetryAfter int
	Error      string
}

// RelayPushResult is the relay's answer to one push batch: per-target verdicts in
// target order, and the key's usage after the batch when the relay reports it.
type RelayPushResult struct {
	Targets []RelayTargetResult
	Usage   *RelayUsage
}

// PushRelayStatus is the admin-facing summary of relay configuration and device readiness.
type PushRelayStatus struct {
	Configured     bool
	KeyPrefix      string
	RelayURL       string
	Check          RelayCheck
	DevicesTotal   int
	DevicesEncrypt int
	DevicesReady   int
	DevicesWaiting int // encrypted with a token but the relay cannot deliver to the platform yet
}

// ServerSignInfo is returned to a pairing device so it can pin the server's signing key.
type ServerSignInfo struct {
	PublicKey string // base64url Ed25519 public key
}

// Relay errors returned by the PushGateway.
var (
	ErrRelayNotConfigured = errors.New("push relay is not set up")
	ErrRelayRejected      = errors.New("push relay rejected the key")
	ErrRelayUnreachable   = errors.New("push relay unreachable")
	ErrRelayRateLimited   = errors.New("push relay rate limit reached")
)

// RelayRateLimitError carries the relay's Retry-After hint.
type RelayRateLimitError struct{ RetryAfterSeconds int }

func (e RelayRateLimitError) Error() string { return ErrRelayRateLimited.Error() }
func (e RelayRateLimitError) Unwrap() error { return ErrRelayRateLimited }

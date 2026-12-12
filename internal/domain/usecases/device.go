package usecases

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

const (
	pairingTTL              = 5 * time.Minute
	pairingRetentionGrace   = 15 * time.Minute
	maxPendingPairings      = 10
	deviceLastSeenThrottle  = 5 * time.Minute
	pairRateLimitThreshold  = 10
	pairRateLimitWindow     = 5 * time.Minute
	maxDeviceNameRunes      = 100
	maxPlatformVersionRunes = 64
	maxAppVersionRunes      = 64
)

// DeviceUseCases manages mobile device pairing, authentication, and revocation.
type DeviceUseCases struct {
	txRunner         ports.TransactionRunner
	clock            ports.Clock
	secretKey        string
	pairMu           sync.Mutex
	pairFailures     int
	pairBlockedUntil time.Time
}

func (uc *DeviceUseCases) pairLimited(now time.Time) bool {
	uc.pairMu.Lock()
	defer uc.pairMu.Unlock()
	if !uc.pairBlockedUntil.IsZero() && now.After(uc.pairBlockedUntil) {
		uc.pairFailures = 0
		uc.pairBlockedUntil = time.Time{}
	}
	return !uc.pairBlockedUntil.IsZero()
}

func (uc *DeviceUseCases) pairFailure(now time.Time) {
	uc.pairMu.Lock()
	defer uc.pairMu.Unlock()
	uc.pairFailures++
	if uc.pairFailures >= pairRateLimitThreshold {
		uc.pairBlockedUntil = now.Add(pairRateLimitWindow)
	}
}

func (uc *DeviceUseCases) pairSuccess() {
	uc.pairMu.Lock()
	defer uc.pairMu.Unlock()
	uc.pairFailures = 0
	uc.pairBlockedUntil = time.Time{}
}

func newRandomHexID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func generateCrockfordCode() (string, error) {
	// 10 random bytes = 80 bits -> 16 5-bit Crockford Base32 symbols.
	var raw [10]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var out [16]byte
	var bitBuf uint64
	var bitCount uint
	idx := 0
	for _, b := range raw {
		bitBuf = (bitBuf << 8) | uint64(b)
		bitCount += 8
		for bitCount >= 5 {
			bitCount -= 5
			out[idx] = entities.CrockfordAlphabet[(bitBuf>>bitCount)&0x1F]
			idx++
		}
	}
	return string(out[:]), nil
}

func generateDeviceToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "tkd_" + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validateDeviceName(raw string, required bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if required {
			return "", entities.InvalidInput("device name must be 1 to 100 characters")
		}
		return "Mobile device", nil
	}
	if utf8.RuneCountInString(trimmed) > maxDeviceNameRunes || hasControlRune(trimmed) {
		return "", entities.InvalidInput("device name must be 1 to 100 characters")
	}
	return trimmed, nil
}

func validatePlatformVersion(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > maxPlatformVersionRunes || hasControlRune(trimmed) {
		return "", entities.InvalidInput("platform version must be at most 64 characters")
	}
	return trimmed, nil
}

func validateAppVersion(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if utf8.RuneCountInString(trimmed) > maxAppVersionRunes || hasControlRune(trimmed) {
		return "", entities.InvalidInput("app version must be at most 64 characters")
	}
	return trimmed, nil
}

// CreatePairing verifies the administrator's current password and issues a 5-minute
// single-use pairing code, resetting the isolated exchange rate limiter on success.
func (uc *DeviceUseCases) CreatePairing(ctx context.Context, password string) (entities.CreatedPairing, error) {
	var account entities.AdminAccount
	if err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var err error
		account, err = r.Admin().GetAccount(ctx)
		return err
	}); err != nil {
		return entities.CreatedPairing{}, err
	}
	if !checkPassword(account.PasswordHash, password) {
		return entities.CreatedPairing{}, entities.ErrInvalidCredentials
	}

	canonical, err := generateCrockfordCode()
	if err != nil {
		return entities.CreatedPairing{}, err
	}
	id, err := newRandomHexID()
	if err != nil {
		return entities.CreatedPairing{}, err
	}
	now := uc.clock().UTC()
	nowUnix := now.Unix()
	expiresAt := now.Add(pairingTTL)
	expiresUnix := expiresAt.Unix()
	cutoffUnix := now.Add(-pairingRetentionGrace).Unix()
	codeHash := entities.PairingCodeHash(canonical)

	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Devices().PrunePairings(ctx, cutoffUnix); err != nil {
			return err
		}
		pending, err := tx.Devices().CountPendingPairings(ctx, nowUnix)
		if err != nil {
			return err
		}
		if pending >= maxPendingPairings {
			return entities.Conflict("too many pending device pairings")
		}
		return tx.Devices().CreatePairing(ctx, id, codeHash, nowUnix, expiresUnix)
	})
	if err != nil {
		return entities.CreatedPairing{}, err
	}

	uc.pairSuccess()
	return entities.CreatedPairing{
		ID:               id,
		Code:             entities.FormatPairingCode(canonical),
		ExpiresAt:        expiresAt.Format(time.RFC3339),
		ExpiresInSeconds: int64(pairingTTL.Seconds()),
	}, nil
}

// PairDevice atomically exchanges a one-time pairing code for a long-lived device token.
func (uc *DeviceUseCases) PairDevice(ctx context.Context, input entities.PairDeviceInput) (entities.PairedDeviceResult, error) {
	now := uc.clock().UTC()
	if uc.pairLimited(now) {
		return entities.PairedDeviceResult{}, entities.ErrRateLimited
	}

	name, err := validateDeviceName(input.DeviceName, false)
	if err != nil {
		return entities.PairedDeviceResult{}, err
	}
	platform, ok := entities.NormalizeDevicePlatform(input.Platform)
	if !ok {
		return entities.PairedDeviceResult{}, entities.InvalidInput("invalid device platform")
	}
	platformVersion, err := validatePlatformVersion(input.PlatformVersion)
	if err != nil {
		return entities.PairedDeviceResult{}, err
	}
	appVersion, err := validateAppVersion(input.AppVersion)
	if err != nil {
		return entities.PairedDeviceResult{}, err
	}
	encKey := strings.TrimSpace(input.EncPublicKey)
	if encKey != "" {
		if _, ok := entities.DecodeX25519PublicKey(encKey); !ok {
			return entities.PairedDeviceResult{}, entities.InvalidInput("enc_public_key must be a base64url X25519 public key")
		}
	}

	canonical, ok := entities.NormalizePairingCode(input.Code)
	if !ok {
		uc.pairFailure(now)
		return entities.PairedDeviceResult{}, entities.ErrInvalidPairingCode
	}
	codeHash := entities.PairingCodeHash(canonical)

	token, err := generateDeviceToken()
	if err != nil {
		return entities.PairedDeviceResult{}, err
	}
	deviceID, err := newRandomHexID()
	if err != nil {
		return entities.PairedDeviceResult{}, err
	}
	tokenPrefix := token[:12]
	tokenHash := entities.DeviceTokenHash(token)
	nowUnix := now.Unix()

	var (
		savedDevice entities.ConnectedDevice
		timeZone    string
		signPub     string
	)
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		pairingID, findErr := tx.Devices().FindPendingPairingByHash(ctx, codeHash, nowUnix)
		if errors.Is(findErr, entities.ErrNotFound) {
			return entities.ErrInvalidPairingCode
		}
		if findErr != nil {
			return findErr
		}
		inserted, insertErr := tx.Devices().InsertDevice(ctx, entities.ConnectedDevice{
			ID:              deviceID,
			Name:            name,
			Platform:        platform,
			PlatformVersion: platformVersion,
			AppVersion:      appVersion,
			TokenPrefix:     tokenPrefix,
			EncPublicKey:    encKey,
		}, tokenHash, nowUnix)
		if insertErr != nil {
			return insertErr
		}
		consumed, consumeErr := tx.Devices().ConsumePairing(ctx, pairingID, deviceID, nowUnix, nowUnix)
		if consumeErr != nil {
			return consumeErr
		}
		if !consumed {
			return entities.ErrInvalidPairingCode
		}
		account, accErr := tx.Admin().GetAccount(ctx)
		if accErr != nil {
			return accErr
		}
		savedDevice = inserted
		timeZone = account.TimeZone
		if encKey != "" {
			signKey, signErr := ensureSignKey(ctx, tx, uc.secretKey)
			if signErr != nil {
				return signErr
			}
			signPub = signPublicKey(signKey)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, entities.ErrInvalidPairingCode) {
			uc.pairFailure(now)
		}
		return entities.PairedDeviceResult{}, err
	}

	uc.pairSuccess()
	return entities.PairedDeviceResult{
		Device:         savedDevice,
		Token:          token,
		ServerTimeZone: timeZone,
		ServerSignKey:  signPub,
	}, nil
}

// GetPairingStatus returns the current status of a pairing code without exposing the secret code.
func (uc *DeviceUseCases) GetPairingStatus(ctx context.Context, id string) (entities.PairingStatusView, bool, error) {
	var (
		pairing entities.DevicePairing
		found   bool
	)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		pairing, readErr = r.Devices().FindPairingByID(ctx, id)
		if errors.Is(readErr, entities.ErrNotFound) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		found = true
		return nil
	})
	if err != nil || !found {
		return entities.PairingStatusView{}, false, err
	}

	nowUnix := uc.clock().UTC().Unix()
	status := entities.PairingStatusPending
	if pairing.ConsumedAt != nil {
		status = entities.PairingStatusPaired
	} else if nowUnix >= pairing.ExpiresAt {
		status = entities.PairingStatusExpired
	}
	return entities.PairingStatusView{
		ID:        pairing.ID,
		Status:    status,
		ExpiresAt: time.Unix(pairing.ExpiresAt, 0).UTC().Format(time.RFC3339),
		Device:    pairing.Device,
	}, true, nil
}

// CancelPairing deletes an unconsumed pairing grant.
func (uc *DeviceUseCases) CancelPairing(ctx context.Context, id string) (bool, error) {
	var (
		deleted bool
		existed bool
	)
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var cancelErr error
		deleted, existed, cancelErr = tx.Devices().CancelPairing(ctx, id)
		return cancelErr
	})
	if err != nil {
		return false, err
	}
	if !existed {
		return false, nil
	}
	if !deleted {
		return true, entities.Conflict("pairing code has already been used")
	}
	return true, nil
}

// AuthenticateDevice validates a Bearer tkd_ token and loads the administrator's
// username and time zone in a ReadTx, then updates last_seen_at in a separate
// WriteTx if stale by at least 5 minutes.
func (uc *DeviceUseCases) AuthenticateDevice(ctx context.Context, rawToken string) (entities.ClientPrincipal, error) {
	if !strings.HasPrefix(rawToken, "tkd_") {
		return entities.ClientPrincipal{}, entities.ErrInvalidDeviceToken
	}
	tokenHash := entities.DeviceTokenHash(rawToken)
	var (
		dev     entities.ConnectedDevice
		account entities.AdminAccount
	)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		dev, readErr = r.Devices().FindDeviceByTokenHash(ctx, tokenHash)
		if errors.Is(readErr, entities.ErrNotFound) {
			return entities.ErrInvalidDeviceToken
		}
		if readErr != nil {
			return readErr
		}
		account, readErr = r.Admin().GetAccount(ctx)
		return readErr
	})
	if err != nil {
		return entities.ClientPrincipal{}, err
	}

	nowUnix := uc.clock().UTC().Unix()
	staleBefore := nowUnix - int64(deviceLastSeenThrottle.Seconds())
	if dev.LastSeenUnix <= staleBefore {
		_ = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
			return tx.Devices().TouchDeviceLastSeen(ctx, dev.ID, nowUnix, staleBefore)
		})
	}

	return entities.ClientPrincipal{
		AuthKind:   entities.AuthKindDevice,
		Username:   account.Username,
		TimeZone:   account.TimeZone,
		TokenHash:  tokenHash,
		DeviceID:   dev.ID,
		DeviceName: dev.Name,
		Actor:      fmt.Sprintf("%s (%s)", account.Username, dev.Name),
	}, nil
}

// ValidateDeviceToken performs a strictly read-only check that a Bearer tkd_ token is active.
func (uc *DeviceUseCases) ValidateDeviceToken(ctx context.Context, rawToken string) bool {
	if !strings.HasPrefix(rawToken, "tkd_") {
		return false
	}
	tokenHash := entities.DeviceTokenHash(rawToken)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		_, err := r.Devices().FindDeviceByTokenHash(ctx, tokenHash)
		return err
	})
	return err == nil
}

// ListDevices returns all currently paired devices ordered newest first.
func (uc *DeviceUseCases) ListDevices(ctx context.Context) ([]entities.ConnectedDevice, error) {
	var devices []entities.ConnectedDevice
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var listErr error
		devices, listErr = r.Devices().ListDevices(ctx)
		return listErr
	})
	return devices, err
}

// RenameDevice updates a paired device's display name.
func (uc *DeviceUseCases) RenameDevice(ctx context.Context, id, rawName string) (entities.ConnectedDevice, bool, error) {
	name, err := validateDeviceName(rawName, true)
	if err != nil {
		return entities.ConnectedDevice{}, false, err
	}
	var (
		updated entities.ConnectedDevice
		found   bool
	)
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var renameErr error
		updated, found, renameErr = tx.Devices().RenameDevice(ctx, id, name)
		return renameErr
	})
	return updated, found, err
}

// RevokeDevice disconnects a paired device by ID.
func (uc *DeviceUseCases) RevokeDevice(ctx context.Context, id string) (bool, error) {
	var deleted bool
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var delErr error
		deleted, delErr = tx.Devices().DeleteDevice(ctx, id)
		return delErr
	})
	return deleted, err
}

// RevokeAllDevices disconnects every paired device and removes all pairing grants.
func (uc *DeviceUseCases) RevokeAllDevices(ctx context.Context) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Devices().DeleteAllDevicesAndPairings(ctx)
	})
}

// CurrentDevice returns the authenticated device's metadata and current server time zone.
func (uc *DeviceUseCases) CurrentDevice(ctx context.Context, deviceID string) (entities.DeviceSelfSummary, bool, error) {
	var (
		dev      entities.ConnectedDevice
		timeZone string
		signPub  string
		relay    entities.RelaySummary
		found    bool
	)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		dev, readErr = r.Devices().FindDeviceByID(ctx, deviceID)
		if errors.Is(readErr, entities.ErrNotFound) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		account, accErr := r.Admin().GetAccount(ctx)
		if accErr != nil {
			return accErr
		}
		timeZone = account.TimeZone
		found = true
		settings, setErr := r.Push().GetSettings(ctx)
		if setErr != nil {
			return setErr
		}
		if settings.RelayKeyEnc != "" {
			relay.Configured = true
			relay.Check = settings.Check
			relay.Used, relay.ResetsAt = settings.Check.UsageAt(uc.clock().UTC().Unix())
		}
		if dev.Encrypted() {
			if key, keyErr := loadSignKey(settings, uc.secretKey); keyErr == nil {
				signPub = signPublicKey(key)
			}
		}
		return nil
	})
	if err != nil || !found {
		return entities.DeviceSelfSummary{}, false, err
	}
	return entities.DeviceSelfSummary{Device: dev, ServerTimeZone: timeZone, ServerSignKey: signPub, Relay: relay}, true, nil
}

// DisconnectSelf revokes the caller's own device token.
func (uc *DeviceUseCases) DisconnectSelf(ctx context.Context, deviceID string) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		_, err := tx.Devices().DeleteDevice(ctx, deviceID)
		return err
	})
}

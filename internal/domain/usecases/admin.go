package usecases

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"golang.org/x/crypto/argon2"
)

// AdminUseCases manages administrator authentication, 2FA, preferences, and tracked sessions.
type AdminUseCases struct {
	txRunner              ports.TransactionRunner
	clock                 ports.Clock
	secretKey             string
	disableLoginRateLimit bool
	authMu                sync.Mutex
	authFailures          int
	authBlockedUntil      time.Time
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
	return fmt.Sprintf("argon2id$v=19$m=19456,t=2,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

func checkPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[0] != "argon2id" || parts[1] != "v=19" {
		return false
	}
	var memory, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return false
	}
	if memory < 19*1024 || memory > 128*1024 || timeCost < 2 || timeCost > 10 || threads < 1 || threads > 4 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(salt) != 16 {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) != 32 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func hashRecoveryCode(code string) string {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func generateRecoveryCodes() ([]string, []string, error) {
	codes := make([]string, 10)
	hashes := make([]string, 10)
	for i := range codes {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		value := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		codes[i] = value[:8] + "-" + value[8:]
		hashes[i] = hashRecoveryCode(codes[i])
	}
	return codes, hashes, nil
}

// Bootstrap creates the initial administrator account if absent.
func (uc *AdminUseCases) Bootstrap(ctx context.Context, username, password string) error {
	// An existing account keeps its password, so skip the costly hash.
	var account entities.AdminAccount
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var err error
		account, err = r.Admin().GetAccount(ctx)
		return err
	})
	if err != nil && !errors.Is(err, entities.ErrNotFound) {
		return err
	}
	if account.PasswordHash != "" {
		return nil
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Admin().BootstrapAccount(ctx, username, hash)
	})
}

func (uc *AdminUseCases) verifySignedSession(value string, now int64) (string, int64, bool) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", 0, false
	}
	parts := strings.Split(string(decoded), ".")
	if len(parts) != 4 {
		return "", 0, false
	}
	expires, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || now >= expires {
		return "", 0, false
	}
	version, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", 0, false
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return "", 0, false
	}
	mac := hmac.New(sha256.New, []byte(uc.secretKey))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1] + "." + parts[2]))
	if !hmac.Equal(gotMAC, mac.Sum(nil)) {
		return "", 0, false
	}
	return entities.SessionHash(value), version, true
}

// ValidateSession verifies the cookie signature before querying SQLite, then checks active session status.
func (uc *AdminUseCases) ValidateSession(ctx context.Context, value string) (string, bool) {
	now := uc.clock().Unix()
	hash, version, ok := uc.verifySignedSession(value, now)
	if !ok {
		return "", false
	}
	var active bool
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var checkErr error
		active, checkErr = r.Admin().SessionActive(ctx, hash, version, now)
		return checkErr
	})
	if err != nil || !active {
		return "", false
	}
	return hash, true
}

// AuthenticateSession verifies the session cookie and loads the operator's username and time zone in one transaction.
func (uc *AdminUseCases) AuthenticateSession(ctx context.Context, value string) (entities.AdminPrincipal, error) {
	now := uc.clock().Unix()
	hash, version, ok := uc.verifySignedSession(value, now)
	if !ok {
		return entities.AdminPrincipal{}, entities.ErrInvalidCredentials
	}
	var principal entities.AdminPrincipal
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		active, err := r.Admin().SessionActive(ctx, hash, version, now)
		if err != nil {
			return err
		}
		if !active {
			return entities.ErrInvalidCredentials
		}
		account, err := r.Admin().GetAccount(ctx)
		if err != nil {
			return err
		}
		principal = entities.AdminPrincipal{
			Username:  account.Username,
			TimeZone:  account.TimeZone,
			TokenHash: hash,
		}
		return nil
	})
	return principal, err
}

func (uc *AdminUseCases) issueSessionTx(ctx context.Context, tx ports.WriteTx, userAgent string, now time.Time) (entities.SessionToken, error) {
	version, err := tx.Admin().SessionVersion(ctx)
	if err != nil {
		return entities.SessionToken{}, err
	}
	expires := now.Add(12 * time.Hour)
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return entities.SessionToken{}, err
	}
	payload := strconv.FormatInt(expires.Unix(), 10) + "." + strconv.FormatInt(version, 10) + "." + base64.RawURLEncoding.EncodeToString(nonce[:])
	mac := hmac.New(sha256.New, []byte(uc.secretKey))
	_, _ = mac.Write([]byte(payload))
	value := base64.RawURLEncoding.EncodeToString([]byte(payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))))
	if err := tx.Admin().CreateSession(ctx, entities.SessionHash(value), version, userAgent, now.Unix(), expires.Unix()); err != nil {
		return entities.SessionToken{}, err
	}
	return entities.SessionToken{Value: value, Expires: expires}, nil
}

func (uc *AdminUseCases) loginLimited(now time.Time) bool {
	uc.authMu.Lock()
	defer uc.authMu.Unlock()
	if !uc.authBlockedUntil.IsZero() && now.After(uc.authBlockedUntil) {
		uc.authFailures = 0
		uc.authBlockedUntil = time.Time{}
	}
	return !uc.authBlockedUntil.IsZero()
}

func (uc *AdminUseCases) loginFailure(now time.Time) {
	uc.authMu.Lock()
	defer uc.authMu.Unlock()
	uc.authFailures++
	if uc.authFailures >= 5 {
		uc.authBlockedUntil = now.Add(5 * time.Minute)
	}
}

func (uc *AdminUseCases) loginSuccess() {
	uc.authMu.Lock()
	defer uc.authMu.Unlock()
	uc.authFailures = 0
	uc.authBlockedUntil = time.Time{}
}

func credentialsMatch(account entities.AdminAccount, username, password string) bool {
	want := sha256.Sum256([]byte(account.Username))
	got := sha256.Sum256([]byte(username))
	return subtle.ConstantTimeCompare(want[:], got[:]) == 1 && checkPassword(account.PasswordHash, password)
}

// Login authenticates username, password, and optional 2FA code.
func (uc *AdminUseCases) Login(ctx context.Context, username, password, code, userAgent string) (entities.LoginResult, error) {
	now := uc.clock()
	if !uc.disableLoginRateLimit && uc.loginLimited(now) {
		return entities.LoginResult{}, entities.ErrRateLimited
	}
	var res entities.LoginResult
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		account, err := tx.Admin().GetAccount(ctx)
		if err != nil {
			return err
		}
		if !credentialsMatch(account, username, password) {
			return entities.ErrInvalidCredentials
		}
		if account.TOTPSecret != "" {
			if code == "" {
				res = entities.LoginResult{Requires2FA: true}
				return nil
			}
			valid, err := uc.consumeSecondFactorTx(ctx, tx, account, code, now)
			if err != nil {
				return err
			}
			if !valid {
				return entities.ErrInvalidCredentials
			}
		}
		token, err := uc.issueSessionTx(ctx, tx, userAgent, now)
		if err != nil {
			return err
		}
		res = entities.LoginResult{Authenticated: true, Token: token}
		return nil
	})
	if err != nil {
		if !uc.disableLoginRateLimit && errors.Is(err, entities.ErrInvalidCredentials) {
			uc.loginFailure(now)
		}
		return entities.LoginResult{}, err
	}
	if !uc.disableLoginRateLimit && res.Authenticated {
		uc.loginSuccess()
	}
	return res, nil
}

// Account returns the administrator account summary.
func (uc *AdminUseCases) Account(ctx context.Context) (entities.AccountSummary, error) {
	var summary entities.AccountSummary
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		summary, readErr = readAccountSummary(ctx, r)
		return readErr
	})
	return summary, err
}

func readAccountSummary(ctx context.Context, r ports.ReadTx) (entities.AccountSummary, error) {
	account, err := r.Admin().GetAccount(ctx)
	if err != nil {
		return entities.AccountSummary{}, err
	}
	count, err := r.Admin().RecoveryCodeCount(ctx)
	if err != nil {
		return entities.AccountSummary{}, err
	}
	return entities.AccountSummary{
		Username:               account.Username,
		Language:               account.Language,
		ThemeMode:              account.ThemeMode,
		TimeZone:               account.TimeZone,
		TOTPEnabled:            account.TOTPSecret != "",
		RecoveryCodesRemaining: count,
	}, nil
}

// ChangePassword updates the password, invalidating older sessions, and issues a new token.
func (uc *AdminUseCases) ChangePassword(ctx context.Context, current, next, userAgent string) (entities.SessionToken, error) {
	if len(next) < 12 || len(next) > 1024 {
		return entities.SessionToken{}, entities.InvalidInput("new password must be 12 to 1024 characters")
	}
	nextHash, err := hashPassword(next)
	if err != nil {
		return entities.SessionToken{}, err
	}
	var token entities.SessionToken
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		account, err := tx.Admin().GetAccount(ctx)
		if err != nil {
			return err
		}
		if !checkPassword(account.PasswordHash, current) {
			return entities.ErrInvalidCredentials
		}
		updated, err := tx.Admin().UpdatePasswordHash(ctx, account.PasswordHash, nextHash)
		if err != nil {
			return err
		}
		if !updated {
			return entities.ErrInvalidCredentials
		}
		token, err = uc.issueSessionTx(ctx, tx, userAgent, uc.clock())
		return err
	})
	return token, err
}

var supportedLanguages = map[string]bool{
	"en": true,
	"es": true,
	"it": true,
	"de": true,
}

// UpdatePreferences validates and saves language, theme mode, and time zone.
func (uc *AdminUseCases) UpdatePreferences(ctx context.Context, language, themeMode, timeZone string) (entities.AccountSummary, error) {
	if !supportedLanguages[language] {
		return entities.AccountSummary{}, entities.InvalidInput("unsupported language")
	}
	if themeMode != "system" && themeMode != "light" && themeMode != "dark" {
		return entities.AccountSummary{}, entities.InvalidInput("invalid theme mode")
	}
	if strings.TrimSpace(timeZone) == "" {
		return entities.AccountSummary{}, entities.InvalidInput("invalid time zone")
	}
	if _, err := time.LoadLocation(timeZone); err != nil {
		return entities.AccountSummary{}, entities.InvalidInput("invalid time zone")
	}
	var summary entities.AccountSummary
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Admin().UpdatePreferences(ctx, language, themeMode, timeZone); err != nil {
			return err
		}
		var readErr error
		summary, readErr = readAccountSummary(ctx, tx)
		return readErr
	})
	return summary, err
}

// Logout removes the given session hash.
func (uc *AdminUseCases) Logout(ctx context.Context, tokenHash string) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Admin().DeleteSession(ctx, tokenHash)
	})
}

// RevokeOtherSessions removes all tracked sessions except currentHash.
func (uc *AdminUseCases) RevokeOtherSessions(ctx context.Context, currentHash string) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Admin().DeleteOtherSessions(ctx, currentHash)
	})
}

// ActiveSessions lists all active administrator sessions.
func (uc *AdminUseCases) ActiveSessions(ctx context.Context, currentHash string) ([]entities.AdminSession, error) {
	var sessions []entities.AdminSession
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		sessions, readErr = r.Admin().ActiveSessions(ctx, currentHash, uc.clock().Unix())
		return readErr
	})
	return sessions, err
}

// BeginTOTPSetup verifies the current password and stores an encrypted pending TOTP secret.
func (uc *AdminUseCases) BeginTOTPSetup(ctx context.Context, password string) (entities.SetupTOTPResult, error) {
	var res entities.SetupTOTPResult
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		account, err := tx.Admin().GetAccount(ctx)
		if err != nil {
			return err
		}
		if !checkPassword(account.PasswordHash, password) {
			return entities.ErrInvalidCredentials
		}
		if account.TOTPSecret != "" {
			return entities.Conflict("2FA is already enabled")
		}
		secret, err := newTOTPSecret()
		if err != nil {
			return err
		}
		encrypted, err := uc.encryptTOTP(secret)
		if err != nil {
			return err
		}
		expiresAt := uc.clock().Add(10 * time.Minute).Unix()
		if err := tx.Admin().SavePendingTOTP(ctx, encrypted, expiresAt); err != nil {
			return err
		}
		res = entities.SetupTOTPResult{Secret: secret, URI: totpURI(account.Username, secret)}
		return nil
	})
	return res, err
}

// ConfirmTOTP verifies the 6-digit code, enables 2FA, generates recovery codes, and renews the session.
func (uc *AdminUseCases) ConfirmTOTP(ctx context.Context, code, userAgent string) ([]string, entities.SessionToken, error) {
	var (
		codes []string
		token entities.SessionToken
	)
	now := uc.clock()
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		account, err := tx.Admin().GetAccount(ctx)
		if err != nil {
			return err
		}
		if account.TOTPSecret != "" || account.PendingSecret == "" || account.PendingExpires <= now.Unix() {
			return entities.Conflict("2FA setup has expired or is unavailable")
		}
		secret, err := uc.decryptTOTP(account.PendingSecret)
		if err != nil {
			return err
		}
		if _, ok := matchingOTPStep(secret, code, now, -1); !ok {
			return entities.InvalidInput("invalid authenticator code")
		}
		var hashes []string
		codes, hashes, err = generateRecoveryCodes()
		if err != nil {
			return err
		}
		ok, err := tx.Admin().EnableTOTP(ctx, account.PendingSecret, hashes)
		if err != nil {
			return err
		}
		if !ok {
			return entities.ErrSecondFactor
		}
		token, err = uc.issueSessionTx(ctx, tx, userAgent, now)
		return err
	})
	return codes, token, err
}

// DisableTOTP verifies password + second factor, disables 2FA, and renews the session.
func (uc *AdminUseCases) DisableTOTP(ctx context.Context, password, code, userAgent string) (entities.SessionToken, error) {
	var token entities.SessionToken
	now := uc.clock()
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := uc.verifyPasswordAndSecondFactorTx(ctx, tx, password, code, now); err != nil {
			return err
		}
		if err := tx.Admin().DisableTOTP(ctx); err != nil {
			return err
		}
		var err error
		token, err = uc.issueSessionTx(ctx, tx, userAgent, now)
		return err
	})
	return token, err
}

// RegenerateRecoveryCodes verifies password + second factor and replaces recovery codes.
func (uc *AdminUseCases) RegenerateRecoveryCodes(ctx context.Context, password, code string) ([]string, error) {
	var codes []string
	now := uc.clock()
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := uc.verifyPasswordAndSecondFactorTx(ctx, tx, password, code, now); err != nil {
			return err
		}
		var hashes []string
		var err error
		codes, hashes, err = generateRecoveryCodes()
		if err != nil {
			return err
		}
		return tx.Admin().ReplaceRecoveryCodes(ctx, hashes)
	})
	return codes, err
}

func (uc *AdminUseCases) verifyPasswordAndSecondFactorTx(ctx context.Context, tx ports.WriteTx, password, code string, now time.Time) error {
	account, err := tx.Admin().GetAccount(ctx)
	if err != nil {
		return err
	}
	if !checkPassword(account.PasswordHash, password) || account.TOTPSecret == "" {
		return entities.ErrInvalidCredentials
	}
	valid, err := uc.consumeSecondFactorTx(ctx, tx, account, code, now)
	if err != nil {
		return err
	}
	if !valid {
		return entities.ErrInvalidCredentials
	}
	return nil
}

// ResetSecurity restores the bootstrap password, clears 2FA, and invalidates existing sessions.
func (uc *AdminUseCases) ResetSecurity(ctx context.Context, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		updated, err := tx.Admin().ResetSecurity(ctx, hash)
		if err != nil {
			return err
		}
		if !updated {
			return entities.ErrNotFound
		}
		return nil
	})
}

// BumpSessionVersion increments session_version, invalidating all existing sessions.
func (uc *AdminUseCases) BumpSessionVersion(ctx context.Context) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Admin().BumpSessionVersion(ctx)
	})
}

// SessionVersion returns the current administrator session_version.
func (uc *AdminUseCases) SessionVersion(ctx context.Context) (int64, error) {
	var version int64
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var readErr error
		version, readErr = r.Admin().SessionVersion(ctx)
		return readErr
	})
	return version, err
}

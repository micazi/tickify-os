package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type adminRepo struct{ q queryer }

func (r adminRepo) BootstrapAccount(ctx context.Context, username, passwordHash string) error {
	var existing int
	err := r.q.QueryRowContext(ctx, `SELECT 1 FROM admin_account WHERE id=1`).Scan(&existing)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = r.q.ExecContext(ctx, `INSERT OR IGNORE INTO admin_account (id,username,password_hash) VALUES (1,?,?)`, username, passwordHash)
	return err
}

func (r adminRepo) GetAccount(ctx context.Context) (entities.AdminAccount, error) {
	var a entities.AdminAccount
	err := r.q.QueryRowContext(ctx, `SELECT username,password_hash,session_version,totp_secret,totp_pending,totp_pending_expires,totp_last_step,language,theme_mode,time_zone FROM admin_account WHERE id=1`).Scan(
		&a.Username, &a.PasswordHash, &a.SessionVersion, &a.TOTPSecret, &a.PendingSecret, &a.PendingExpires, &a.TOTPLastStep, &a.Language, &a.ThemeMode, &a.TimeZone,
	)
	return a, mapErr(err)
}

func (r adminRepo) UpdatePasswordHash(ctx context.Context, expectedCurrentHash, newHash string) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE admin_account SET password_hash=?,session_version=session_version+1 WHERE id=1 AND password_hash=?`, newHash, expectedCurrentHash)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		return false, err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE consumed_at IS NULL`); err != nil {
		return false, err
	}
	return true, nil
}

func (r adminRepo) UpdatePreferences(ctx context.Context, language, themeMode, timeZone string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE admin_account SET language=?,theme_mode=?,time_zone=? WHERE id=1`, language, themeMode, timeZone)
	return err
}

func (r adminRepo) SessionVersion(ctx context.Context) (int64, error) {
	var version int64
	err := r.q.QueryRowContext(ctx, `SELECT session_version FROM admin_account WHERE id=1`).Scan(&version)
	return version, mapErr(err)
}

func (r adminRepo) BumpSessionVersion(ctx context.Context) error {
	_, err := r.q.ExecContext(ctx, `UPDATE admin_account SET session_version=session_version+1 WHERE id=1`)
	return err
}

func (r adminRepo) UpdateTOTPLastStep(ctx context.Context, step int64) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE admin_account SET totp_last_step=? WHERE id=1 AND totp_last_step<?`, step, step)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r adminRepo) SavePendingTOTP(ctx context.Context, encrypted string, expiresAt int64) error {
	_, err := r.q.ExecContext(ctx, `UPDATE admin_account SET totp_pending=?,totp_pending_expires=? WHERE id=1`, encrypted, expiresAt)
	return err
}

func (r adminRepo) EnableTOTP(ctx context.Context, pending string, recoveryHashes []string) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE admin_account SET totp_secret=?,totp_pending='',totp_pending_expires=0,totp_last_step=-1,session_version=session_version+1 WHERE id=1 AND totp_pending=?`, pending, pending)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		return false, err
	}
	if err := r.ReplaceRecoveryCodes(ctx, recoveryHashes); err != nil {
		return false, err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE consumed_at IS NULL`); err != nil {
		return false, err
	}
	return true, nil
}

func (r adminRepo) ConsumeRecoveryCode(ctx context.Context, codeHash string) (bool, error) {
	result, err := r.q.ExecContext(ctx, `DELETE FROM admin_recovery_codes WHERE hash=?`, codeHash)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (r adminRepo) ReplaceRecoveryCodes(ctx context.Context, recoveryHashes []string) error {
	if _, err := r.q.ExecContext(ctx, `DELETE FROM admin_recovery_codes`); err != nil {
		return err
	}
	for _, hash := range recoveryHashes {
		if _, err := r.q.ExecContext(ctx, `INSERT INTO admin_recovery_codes (hash) VALUES (?)`, hash); err != nil {
			return err
		}
	}
	return nil
}

func (r adminRepo) RecoveryCodeCount(ctx context.Context) (int, error) {
	var count int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_recovery_codes`).Scan(&count)
	return count, err
}

func (r adminRepo) DisableTOTP(ctx context.Context) error {
	if _, err := r.q.ExecContext(ctx, `UPDATE admin_account SET totp_secret='',totp_pending='',totp_pending_expires=0,totp_last_step=-1,session_version=session_version+1 WHERE id=1`); err != nil {
		return err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM admin_recovery_codes`); err != nil {
		return err
	}
	_, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE consumed_at IS NULL`)
	return err
}

func (r adminRepo) ResetSecurity(ctx context.Context, passwordHash string) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE admin_account SET password_hash=?,totp_secret='',totp_pending='',totp_pending_expires=0,totp_last_step=-1,session_version=session_version+1 WHERE id=1`, passwordHash)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected != 1 {
		return false, err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM admin_recovery_codes`); err != nil {
		return false, err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings`); err != nil {
		return false, err
	}
	if _, err := r.q.ExecContext(ctx, `DELETE FROM connected_devices`); err != nil {
		return false, err
	}
	return true, nil
}

func (r adminRepo) CreateSession(ctx context.Context, hash string, version int64, userAgent string, createdAt, expiresAt int64) error {
	if _, err := r.q.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at<=? OR session_version<>(SELECT session_version FROM admin_account WHERE id=1)`, createdAt); err != nil {
		return err
	}
	_, err := r.q.ExecContext(ctx, `INSERT INTO admin_sessions (token_hash,session_version,user_agent,created_at,expires_at) VALUES (?,?,?,?,?)`, hash, version, userAgent, createdAt, expiresAt)
	return err
}

func (r adminRepo) SessionActive(ctx context.Context, hash string, version, now int64) (bool, error) {
	var active bool
	err := r.q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM admin_sessions WHERE token_hash=? AND session_version=? AND expires_at>? AND session_version=(SELECT session_version FROM admin_account WHERE id=1))`, hash, version, now).Scan(&active)
	return active, err
}

func (r adminRepo) DeleteSession(ctx context.Context, hash string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash=?`, hash)
	return err
}

func (r adminRepo) DeleteOtherSessions(ctx context.Context, currentHash string) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash<>?`, currentHash)
	return err
}

func (r adminRepo) ActiveSessions(ctx context.Context, currentHash string, now int64) ([]entities.AdminSession, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT token_hash,user_agent,created_at,expires_at FROM admin_sessions WHERE expires_at>? AND session_version=(SELECT session_version FROM admin_account WHERE id=1) ORDER BY (token_hash=?) DESC,created_at DESC,token_hash`, now, currentHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []entities.AdminSession{}
	for rows.Next() {
		var hash string
		var created, expires int64
		var session entities.AdminSession
		if err := rows.Scan(&hash, &session.UserAgent, &created, &expires); err != nil {
			return nil, err
		}
		session.Current = hash == currentHash
		session.CreatedAt = time.Unix(created, 0).UTC().Format(time.RFC3339)
		session.ExpiresAt = time.Unix(expires, 0).UTC().Format(time.RFC3339)
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

type appearanceRepo struct{ q queryer }

func logoColumns(mode string) (string, string, bool) {
	if mode == "light" {
		return "logo_light", "logo_light_mime", true
	}
	if mode == "dark" {
		return "logo_dark", "logo_dark_mime", true
	}
	return "", "", false
}

func (r appearanceRepo) GetAppearance(ctx context.Context) (entities.Appearance, error) {
	var a entities.Appearance
	err := r.q.QueryRowContext(ctx, `SELECT light_primary,dark_primary,logo_light IS NOT NULL,logo_dark IS NOT NULL,version FROM appearance WHERE id=1`).Scan(
		&a.LightPrimary, &a.DarkPrimary, &a.LightLogo, &a.DarkLogo, &a.Version,
	)
	return a, mapErr(err)
}

func (r appearanceRepo) SetColors(ctx context.Context, lightPrimary, darkPrimary string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE appearance SET light_primary=?,dark_primary=?,version=version+1 WHERE id=1`, strings.ToUpper(lightPrimary), strings.ToUpper(darkPrimary))
	return err
}

func (r appearanceRepo) SetLogo(ctx context.Context, mode, mime string, data []byte) error {
	column, mimeColumn, ok := logoColumns(mode)
	if !ok {
		return entities.InvalidInput("mode must be light or dark")
	}
	_, err := r.q.ExecContext(ctx, fmt.Sprintf(`UPDATE appearance SET %s=?,%s=?,version=version+1 WHERE id=1`, column, mimeColumn), data, mime)
	return err
}

func (r appearanceRepo) ClearLogo(ctx context.Context, mode string) error {
	column, mimeColumn, ok := logoColumns(mode)
	if !ok {
		return entities.InvalidInput("mode must be light or dark")
	}
	_, err := r.q.ExecContext(ctx, fmt.Sprintf(`UPDATE appearance SET %s=NULL,%s='',version=version+1 WHERE id=1`, column, mimeColumn))
	return err
}

func (r appearanceRepo) GetLogo(ctx context.Context, mode string) ([]byte, string, error) {
	column, mimeColumn, ok := logoColumns(mode)
	if !ok {
		return nil, "", entities.InvalidInput("mode must be light or dark")
	}
	var data []byte
	var mime string
	err := r.q.QueryRowContext(ctx, fmt.Sprintf(`SELECT %s,%s FROM appearance WHERE id=1`, column, mimeColumn)).Scan(&data, &mime)
	return data, mime, mapErr(err)
}

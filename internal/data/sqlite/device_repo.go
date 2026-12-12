package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type deviceRepo struct{ q queryer }

const deviceColumns = `id, name, platform, platform_version, app_version, token_prefix, created_at, last_seen_at, enc_public_key, push_token, push_env, push_status`

func (r deviceRepo) PrunePairings(ctx context.Context, cutoffUnix int64) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE (consumed_at IS NOT NULL AND consumed_at <= ?) OR expires_at <= ?`, cutoffUnix, cutoffUnix)
	return err
}

func (r deviceRepo) CountPendingPairings(ctx context.Context, nowUnix int64) (int, error) {
	var count int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_pairings WHERE consumed_at IS NULL AND expires_at > ?`, nowUnix).Scan(&count)
	return count, err
}

func (r deviceRepo) CreatePairing(ctx context.Context, id, codeHash string, createdAt, expiresAt int64) error {
	_, err := r.q.ExecContext(ctx, `INSERT INTO device_pairings (id, code_hash, created_at, expires_at) VALUES (?, ?, ?, ?)`, id, codeHash, createdAt, expiresAt)
	return err
}

func (r deviceRepo) FindPairingByID(ctx context.Context, id string) (entities.DevicePairing, error) {
	var (
		p              entities.DevicePairing
		consumedAt     sql.NullInt64
		devID          sql.NullString
		devName        sql.NullString
		devPlatform    sql.NullString
		devPlatformVer sql.NullString
		devAppVer      sql.NullString
		devPrefix      sql.NullString
		devCreatedAt   sql.NullInt64
		devLastSeen    sql.NullInt64
		devEncKey      sql.NullString
	)
	err := r.q.QueryRowContext(ctx, `
		SELECT p.id, p.code_hash, p.created_at, p.expires_at, p.consumed_at,
		       d.id, d.name, d.platform, d.platform_version, d.app_version, d.token_prefix, d.created_at, d.last_seen_at, d.enc_public_key
		FROM device_pairings p
		LEFT JOIN connected_devices d ON d.id = p.device_id
		WHERE p.id = ?
	`, id).Scan(
		&p.ID, &p.CodeHash, &p.CreatedAt, &p.ExpiresAt, &consumedAt,
		&devID, &devName, &devPlatform, &devPlatformVer, &devAppVer, &devPrefix, &devCreatedAt, &devLastSeen, &devEncKey,
	)
	if err != nil {
		return entities.DevicePairing{}, mapErr(err)
	}
	if consumedAt.Valid {
		v := consumedAt.Int64
		p.ConsumedAt = &v
	}
	if devID.Valid {
		p.Device = &entities.ConnectedDevice{
			ID:              devID.String,
			Name:            devName.String,
			Platform:        entities.DevicePlatform(devPlatform.String),
			PlatformVersion: devPlatformVer.String,
			AppVersion:      devAppVer.String,
			TokenPrefix:     devPrefix.String,
			CreatedAt:       time.Unix(devCreatedAt.Int64, 0).UTC().Format(time.RFC3339),
			LastSeenAt:      time.Unix(devLastSeen.Int64, 0).UTC().Format(time.RFC3339),
			LastSeenUnix:    devLastSeen.Int64,
			EncPublicKey:    devEncKey.String,
		}
	}
	return p, nil
}

func (r deviceRepo) FindPendingPairingByHash(ctx context.Context, codeHash string, nowUnix int64) (string, error) {
	var id string
	err := r.q.QueryRowContext(ctx, `SELECT id FROM device_pairings WHERE code_hash = ? AND consumed_at IS NULL AND expires_at > ?`, codeHash, nowUnix).Scan(&id)
	return id, mapErr(err)
}

func (r deviceRepo) ConsumePairing(ctx context.Context, pairingID, deviceID string, consumedAt, nowUnix int64) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE device_pairings SET consumed_at = ?, device_id = ? WHERE id = ? AND consumed_at IS NULL AND expires_at > ?`, consumedAt, deviceID, pairingID, nowUnix)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r deviceRepo) CancelPairing(ctx context.Context, id string) (bool, bool, error) {
	result, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE id = ? AND consumed_at IS NULL`, id)
	if err != nil {
		return false, false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, false, err
	}
	if affected == 1 {
		return true, true, nil
	}
	var exists int
	err = r.q.QueryRowContext(ctx, `SELECT 1 FROM device_pairings WHERE id = ?`, id).Scan(&exists)
	if err == sql.ErrNoRows {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return false, true, nil
}

func (r deviceRepo) InsertDevice(ctx context.Context, dev entities.ConnectedDevice, tokenHash string, createdAtUnix int64) (entities.ConnectedDevice, error) {
	_, err := r.q.ExecContext(ctx, `
		INSERT INTO connected_devices (id, name, platform, platform_version, app_version, token_hash, token_prefix, created_at, last_seen_at, enc_public_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, dev.ID, dev.Name, string(dev.Platform), dev.PlatformVersion, dev.AppVersion, tokenHash, dev.TokenPrefix, createdAtUnix, createdAtUnix, dev.EncPublicKey)
	if err != nil {
		return entities.ConnectedDevice{}, err
	}
	stampRFC := time.Unix(createdAtUnix, 0).UTC().Format(time.RFC3339)
	dev.CreatedAt = stampRFC
	dev.LastSeenAt = stampRFC
	dev.LastSeenUnix = createdAtUnix
	return dev, nil
}

func scanDevice(scanner interface{ Scan(...any) error }) (entities.ConnectedDevice, error) {
	var (
		dev       entities.ConnectedDevice
		platform  string
		createdAt int64
		lastSeen  int64
	)
	var pushEnv, pushStatus string
	if err := scanner.Scan(&dev.ID, &dev.Name, &platform, &dev.PlatformVersion, &dev.AppVersion, &dev.TokenPrefix, &createdAt, &lastSeen,
		&dev.EncPublicKey, &dev.PushToken, &pushEnv, &pushStatus); err != nil {
		return entities.ConnectedDevice{}, err
	}
	dev.PushEnv = entities.PushEnv(pushEnv)
	dev.PushStatus = entities.DevicePushStatus(pushStatus)
	dev.Platform = entities.DevicePlatform(platform)
	dev.CreatedAt = time.Unix(createdAt, 0).UTC().Format(time.RFC3339)
	dev.LastSeenAt = time.Unix(lastSeen, 0).UTC().Format(time.RFC3339)
	dev.LastSeenUnix = lastSeen
	return dev, nil
}

func (r deviceRepo) FindDeviceByTokenHash(ctx context.Context, tokenHash string) (entities.ConnectedDevice, error) {
	row := r.q.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM connected_devices WHERE token_hash = ?`, tokenHash)
	dev, err := scanDevice(row)
	return dev, mapErr(err)
}

func (r deviceRepo) FindDeviceByID(ctx context.Context, id string) (entities.ConnectedDevice, error) {
	row := r.q.QueryRowContext(ctx, `SELECT `+deviceColumns+` FROM connected_devices WHERE id = ?`, id)
	dev, err := scanDevice(row)
	return dev, mapErr(err)
}

func (r deviceRepo) TouchDeviceLastSeen(ctx context.Context, id string, nowUnix, staleBeforeUnix int64) error {
	_, err := r.q.ExecContext(ctx, `UPDATE connected_devices SET last_seen_at = ? WHERE id = ? AND last_seen_at <= ?`, nowUnix, id, staleBeforeUnix)
	return err
}

func (r deviceRepo) ListDevices(ctx context.Context) ([]entities.ConnectedDevice, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+deviceColumns+` FROM connected_devices ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []entities.ConnectedDevice{}
	for rows.Next() {
		dev, scanErr := scanDevice(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		devices = append(devices, dev)
	}
	return devices, rows.Err()
}

func (r deviceRepo) RenameDevice(ctx context.Context, id, name string) (entities.ConnectedDevice, bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE connected_devices SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return entities.ConnectedDevice{}, false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return entities.ConnectedDevice{}, false, err
	}
	dev, err := r.FindDeviceByID(ctx, id)
	if err != nil {
		return entities.ConnectedDevice{}, false, err
	}
	return dev, true, nil
}

func (r deviceRepo) DeleteDevice(ctx context.Context, id string) (bool, error) {
	result, err := r.q.ExecContext(ctx, `DELETE FROM connected_devices WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r deviceRepo) DeleteAllDevicesAndPairings(ctx context.Context) error {
	if _, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings`); err != nil {
		return err
	}
	_, err := r.q.ExecContext(ctx, `DELETE FROM connected_devices`)
	return err
}

func (r deviceRepo) DeletePendingPairings(ctx context.Context) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM device_pairings WHERE consumed_at IS NULL`)
	return err
}

func (r deviceRepo) SetDevicePushToken(ctx context.Context, id string, env entities.PushEnv, token string, nowUnix int64) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE connected_devices SET push_token = ?, push_env = ?, push_status = '', push_updated_at = ? WHERE id = ?`, token, string(env), nowUnix, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r deviceRepo) ClearDevicePushToken(ctx context.Context, id string, nowUnix int64) (bool, error) {
	result, err := r.q.ExecContext(ctx, `UPDATE connected_devices SET push_token = '', push_env = '', push_status = '', push_updated_at = ? WHERE id = ?`, nowUnix, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r deviceRepo) SetDevicePushStatus(ctx context.Context, id string, status entities.DevicePushStatus) error {
	_, err := r.q.ExecContext(ctx, `UPDATE connected_devices SET push_status = ? WHERE id = ?`, string(status), id)
	return err
}

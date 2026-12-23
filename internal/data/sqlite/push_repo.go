package sqlite

import (
	"context"
	"database/sql"
	"strings"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type pushRepo struct{ q queryer }

func (r pushRepo) GetSettings(ctx context.Context) (entities.PushSettings, error) {
	var (
		s         entities.PushSettings
		status    string
		platforms string
		cap       sql.NullInt64
	)
	err := r.q.QueryRowContext(ctx, `
		SELECT instance_id, sign_key_enc, relay_key_enc, relay_key_prefix,
		       check_at, check_status, check_detail, check_key_name, check_platforms, check_plan, check_monthly_cap, check_used, check_resets_at
		FROM push_settings WHERE id = 1
	`).Scan(&s.InstanceID, &s.SignKeyEnc, &s.RelayKeyEnc, &s.RelayKeyPrefix,
		&s.Check.At, &status, &s.Check.Detail, &s.Check.KeyName, &platforms, &s.Check.Plan, &cap, &s.Check.UsedInMonth, &s.Check.ResetsAt)
	if err != nil {
		return entities.PushSettings{}, mapErr(err)
	}
	s.Check.Status = entities.RelayCheckStatus(status)
	if platforms != "" {
		s.Check.Platforms = strings.Split(platforms, ",")
	}
	if cap.Valid {
		v := cap.Int64
		s.Check.MonthlyCap = &v
	}
	return s, nil
}

func (r pushRepo) SetInstanceID(ctx context.Context, instanceID string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE push_settings SET instance_id = ? WHERE id = 1 AND instance_id = ''`, instanceID)
	return err
}

func (r pushRepo) SetSignKey(ctx context.Context, encrypted string) error {
	_, err := r.q.ExecContext(ctx, `UPDATE push_settings SET sign_key_enc = ? WHERE id = 1`, encrypted)
	return err
}

func (r pushRepo) SetRelayKey(ctx context.Context, encrypted, prefix string) error {
	_, err := r.q.ExecContext(ctx, `
		UPDATE push_settings SET relay_key_enc = ?, relay_key_prefix = ?,
		       check_at = 0, check_status = '', check_detail = '', check_key_name = '', check_platforms = '', check_plan = '', check_monthly_cap = NULL, check_used = 0, check_resets_at = 0
		WHERE id = 1`, encrypted, prefix)
	return err
}

func (r pushRepo) ClearRelayKey(ctx context.Context) error {
	return r.SetRelayKey(ctx, "", "")
}

func (r pushRepo) SaveCheck(ctx context.Context, c entities.RelayCheck) error {
	var cap any
	if c.MonthlyCap != nil {
		cap = *c.MonthlyCap
	}
	_, err := r.q.ExecContext(ctx, `
		UPDATE push_settings SET check_at = ?, check_status = ?, check_detail = ?, check_key_name = ?, check_platforms = ?, check_plan = ?, check_monthly_cap = ?, check_used = ?, check_resets_at = ?
		WHERE id = 1`, c.At, string(c.Status), c.Detail, c.KeyName, strings.Join(c.Platforms, ","), c.Plan, cap, c.UsedInMonth, c.ResetsAt)
	return err
}

func (r pushRepo) Enqueue(ctx context.Context, it entities.PushOutboxItem) (bool, error) {
	urgent := 0
	if it.Urgent {
		urgent = 1
	}
	result, err := r.q.ExecContext(ctx, `
		INSERT OR IGNORE INTO push_outbox (tick_id, event, device_id, payload, urgent, created_at, next_attempt_at, attempts)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)`, it.TickID, string(it.Event), it.DeviceID, it.Payload, urgent, it.CreatedAt, it.NextAttemptAt)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

func (r pushRepo) Due(ctx context.Context, nowUnix int64, limit int) ([]entities.PushOutboxItem, error) {
	rows, err := r.q.QueryContext(ctx, `
		SELECT id, tick_id, event, device_id, payload, urgent, created_at, next_attempt_at, attempts
		FROM push_outbox WHERE next_attempt_at <= ? ORDER BY next_attempt_at, id LIMIT ?`, nowUnix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entities.PushOutboxItem
	for rows.Next() {
		var (
			it     entities.PushOutboxItem
			event  string
			urgent int
		)
		if err := rows.Scan(&it.ID, &it.TickID, &event, &it.DeviceID, &it.Payload, &urgent, &it.CreatedAt, &it.NextAttemptAt, &it.Attempts); err != nil {
			return nil, err
		}
		it.Event = entities.PushEvent(event)
		it.Urgent = urgent == 1
		out = append(out, it)
	}
	return out, rows.Err()
}

func (r pushRepo) NextAttempt(ctx context.Context) (int64, bool, error) {
	var next sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT MIN(next_attempt_at) FROM push_outbox`).Scan(&next)
	return next.Int64, next.Valid, err
}

func (r pushRepo) Delete(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		if _, err := r.q.ExecContext(ctx, `DELETE FROM push_outbox WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (r pushRepo) Reschedule(ctx context.Context, id int64, nextAttemptAt int64, attempts int) error {
	_, err := r.q.ExecContext(ctx, `UPDATE push_outbox SET next_attempt_at = ?, attempts = ? WHERE id = ?`, nextAttemptAt, attempts, id)
	return err
}

func (r pushRepo) DeleteOlderThan(ctx context.Context, createdBeforeUnix int64) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM push_outbox WHERE created_at < ?`, createdBeforeUnix)
	return err
}

func (r pushRepo) DeleteAll(ctx context.Context) error {
	_, err := r.q.ExecContext(ctx, `DELETE FROM push_outbox`)
	return err
}

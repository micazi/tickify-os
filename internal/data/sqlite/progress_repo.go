package sqlite

import (
	"context"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

type progressRepo struct{ q queryer }

func (r progressRepo) FindByExternalID(ctx context.Context, tickerID, externalID string) (entities.Tick, string, error) {
	var id, hash string
	err := r.q.QueryRowContext(ctx, `SELECT tick_id, request_hash FROM progress_ticks WHERE ticker_id=? AND external_id=?`, tickerID, externalID).Scan(&id, &hash)
	if err != nil {
		return entities.Tick{}, "", mapErr(err)
	}
	ht, err := loadTick(ctx, r.q, id, true)
	if err != nil {
		return entities.Tick{}, "", mapErr(err)
	}
	tick, err := tickToEntity(ht)
	return tick, hash, err
}

func (r progressRepo) FindByID(ctx context.Context, id string, withChildren bool) (entities.Tick, string, error) {
	var hash string
	err := r.q.QueryRowContext(ctx, `SELECT request_hash FROM progress_ticks WHERE tick_id=?`, id).Scan(&hash)
	if err != nil {
		return entities.Tick{}, "", mapErr(err)
	}
	ht, err := loadTick(ctx, r.q, id, withChildren)
	if err != nil {
		return entities.Tick{}, "", mapErr(err)
	}
	tick, err := tickToEntity(ht)
	return tick, hash, err
}

func (r progressRepo) Insert(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	ht, err := tickFromEntity(tick)
	if err != nil {
		return entities.Tick{}, err
	}
	if err := insertBaseTick(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	p := ht.Progress
	p.TickID = ht.Tick.ID
	_, err = r.q.ExecContext(ctx,
		`INSERT INTO progress_ticks(tick_id,ticker_id,external_id,parent_tick_id,progress_type,raw_total,raw_current,percentage,allocation,status,client_sequence,request_hash,inactivity_timeout_seconds,last_activity_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ht.Tick.ID, ht.Tick.TickerID, p.ExternalID, p.ParentTickID, p.ProgressType, p.RawTotal, p.RawCurrent, p.Percentage, p.Allocation, p.Status, p.ClientSequence, requestHash, p.InactivityTimeoutSeconds, p.LastActivityAt,
	)
	if err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	return tickToEntity(ht)
}

func (r progressRepo) Update(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	ht, err := tickFromEntity(tick)
	if err != nil {
		return entities.Tick{}, err
	}
	p := ht.Progress
	_, err = r.q.ExecContext(ctx,
		`UPDATE progress_ticks SET raw_current=?,percentage=?,status=?,client_sequence=?,request_hash=?,inactivity_timeout_seconds=?,last_activity_at=?,acknowledged=? WHERE tick_id=?`,
		p.RawCurrent, p.Percentage, p.Status, p.ClientSequence, requestHash, p.InactivityTimeoutSeconds, p.LastActivityAt, p.Acknowledged, ht.Tick.ID,
	)
	if err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	return tickToEntity(ht)
}

func (r progressRepo) Acknowledge(ctx context.Context, id string, _ time.Time) error {
	_, err := r.q.ExecContext(ctx, `UPDATE progress_ticks SET acknowledged=1 WHERE tick_id=?`, id)
	return err
}

// expirableProgress selects the Progress Ticks that inactivity can still fail.
const expirableProgress = `
	FROM progress_ticks p
	LEFT JOIN progress_ticks parent ON parent.tick_id = p.parent_tick_id
	WHERE p.status = 'ongoing'
	  AND p.inactivity_timeout_seconds > 0
	  AND (p.parent_tick_id IS NULL OR parent.status = 'ongoing')`

func (r progressRepo) ListOngoingIDs(ctx context.Context) ([]string, error) {
	return queryStrings(ctx, r.q, `SELECT p.tick_id`+expirableProgress)
}

func (r progressRepo) RecordEvent(ctx context.Context, tick entities.Tick, now time.Time) (entities.Tick, error) {
	ht, err := tickFromEntity(tick)
	if err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	return tickToEntity(ht)
}

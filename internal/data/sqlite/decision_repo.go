package sqlite

import (
	"context"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

type decisionRepo struct{ q queryer }

func (r decisionRepo) FindByRequestID(ctx context.Context, tickerID, requestID string) (string, string, error) {
	var tickID, hash string
	err := r.q.QueryRowContext(ctx, `SELECT tick_id, request_hash FROM decisions WHERE ticker_id=? AND request_id=?`, tickerID, requestID).Scan(&tickID, &hash)
	return tickID, hash, mapErr(err)
}

func (r decisionRepo) FindByID(ctx context.Context, id, owner string) (entities.Tick, error) {
	ht, err := loadTick(ctx, r.q, id, false)
	if err != nil {
		return entities.Tick{}, mapErr(err)
	}
	if ht.Decision == nil || (owner != "" && owner != ht.Tick.TickerID) {
		return entities.Tick{}, entities.ErrNotFound
	}
	return tickToEntity(ht)
}

func (r decisionRepo) Insert(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	ht, err := tickFromEntity(tick)
	if err != nil {
		return entities.Tick{}, err
	}
	if err := insertBaseTick(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	d := ht.Decision
	d.TickID = ht.Tick.ID
	_, err = r.q.ExecContext(ctx,
		`INSERT INTO decisions(tick_id,ticker_id,request_id,request_hash,await_mode,timeout_seconds,deadline_at,default_option,status) VALUES(?,?,?,?,?,?,?,?,?)`,
		ht.Tick.ID, ht.Tick.TickerID, d.RequestID, requestHash, d.AwaitMode, d.TimeoutSeconds, d.DeadlineAt, d.DefaultOption, d.Status,
	)
	if err != nil {
		return entities.Tick{}, err
	}
	for i, o := range ht.Options {
		if _, err := r.q.ExecContext(ctx, `INSERT INTO decision_options(decision_id,option_id,label,position) VALUES(?,?,?,?)`, ht.Tick.ID, o.OptionID, o.Label, i); err != nil {
			return entities.Tick{}, err
		}
	}
	createdAt := stamp(now)
	ht.Audit = append(ht.Audit, decisionAuditRow{DecisionID: ht.Tick.ID, Event: "created", Actor: "ticker", At: createdAt})
	if _, err := r.q.ExecContext(ctx, `INSERT INTO decision_audit(decision_id,event,actor,at) VALUES(?,?,?,?)`, ht.Tick.ID, "created", "ticker", createdAt); err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	return tickToEntity(ht)
}

func (r decisionRepo) Resolve(ctx context.Context, tick entities.Tick, auditEvent entities.DecisionAuditEvent, now time.Time) (entities.Tick, error) {
	ht, err := tickFromEntity(tick)
	if err != nil {
		return entities.Tick{}, err
	}
	if ht.Decision == nil {
		return entities.Tick{}, entities.ErrNotFound
	}
	d := ht.Decision
	result, err := r.q.ExecContext(ctx,
		`UPDATE decisions SET status=?,selected_option=?,resolved_by=?,resolution_reason=?,resolved_at=? WHERE tick_id=? AND status='awaiting_decision'`,
		d.Status, d.SelectedOption, d.ResolvedBy, d.ResolutionReason, d.ResolvedAt, ht.Tick.ID,
	)
	if err != nil {
		return entities.Tick{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return entities.Tick{}, err
	}
	if affected != 1 {
		return entities.Tick{}, mapErr(errRowNotUpdated)
	}
	if _, err := r.q.ExecContext(ctx, `INSERT INTO decision_audit(decision_id,event,actor,option_id,at) VALUES(?,?,?,?,?)`,
		ht.Tick.ID, auditEvent.Event, auditEvent.Actor, auditEvent.OptionID, auditEvent.At); err != nil {
		return entities.Tick{}, err
	}
	if err := recordTickEvent(ctx, r.q, &ht.Tick, now); err != nil {
		return entities.Tick{}, err
	}
	return tickToEntity(ht)
}

func (r decisionRepo) ListAwaitingDeadlines(ctx context.Context) ([]ports.AwaitingDecision, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT tick_id, deadline_at FROM decisions WHERE status='awaiting_decision'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ports.AwaitingDecision{}
	for rows.Next() {
		var d ports.AwaitingDecision
		if err := rows.Scan(&d.ID, &d.DeadlineAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

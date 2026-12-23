package sqlite

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// The deadlines are compared here, not in SQL: stored RFC3339Nano text drops
// trailing zeros, so it does not sort by time.

// Deadlines is one look at the deadlines of a kind of Tick.
type Deadlines struct {
	// Next is the earliest deadline still ahead; zero when there is none.
	Next time.Time
	// Due lists the Ticks whose deadline has passed.
	Due []string
	// Unreadable names the stored deadlines that cannot be read and were left out.
	Unreadable error
}

// add takes in a stored time, to which after is added to make the deadline.
func (d *Deadlines) add(id, stored string, after time.Duration, now time.Time) {
	at, err := time.Parse(time.RFC3339Nano, stored)
	if err != nil {
		d.Unreadable = errors.Join(d.Unreadable, fmt.Errorf("unreadable deadline of Tick %s: %w", id, err))
		return
	}
	switch deadline := at.Add(after); {
	case !now.Before(deadline):
		d.Due = append(d.Due, id)
	case d.Next.IsZero() || deadline.Before(d.Next):
		d.Next = deadline
	}
}

// DecisionDeadlines looks at the awaiting Decisions.
func (s *Store) DecisionDeadlines(ctx context.Context, now time.Time) (Deadlines, error) {
	var found Deadlines
	awaiting, err := decisionRepo{q: s.db}.ListAwaitingDeadlines(ctx)
	if err != nil {
		return found, err
	}
	for _, decision := range awaiting {
		found.add(decision.ID, decision.DeadlineAt, 0, now)
	}
	return found, nil
}

// ProgressDeadlines looks at the Progress Ticks that inactivity can still fail.
func (s *Store) ProgressDeadlines(ctx context.Context, now time.Time) (Deadlines, error) {
	var found Deadlines
	rows, err := s.db.QueryContext(ctx, `SELECT p.tick_id, p.last_activity_at, p.inactivity_timeout_seconds`+expirableProgress)
	if err != nil {
		return found, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, lastActivity string
			timeout          int64
		)
		if err := rows.Scan(&id, &lastActivity, &timeout); err != nil {
			return found, err
		}
		found.add(id, lastActivity, time.Duration(timeout)*time.Second, now)
	}
	return found, rows.Err()
}

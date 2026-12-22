package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

const rollbackTimeout = 5 * time.Second

var errRowNotUpdated = errors.New("row not updated")

var _ ports.TransactionRunner = (*Store)(nil)

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type queryer interface {
	execer
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Write runs fn inside an atomic immediate write transaction with busy retry.
// Commit errors are never retried.
func (s *Store) Write(ctx context.Context, fn func(ports.WriteTx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for attempt := 0; ; attempt++ {
		err, retry := s.writeOnce(ctx, func(q queryer) error {
			return fn(txScope{q: q})
		})
		if !retry || attempt == 7 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond << attempt):
		}
	}
}

func (s *Store) writeOnce(ctx context.Context, fn func(queryer) error) (err error, retry bool) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err, sqliteBusy(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err, sqliteBusy(err)
	}
	committed := false
	defer func() {
		if !committed {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			_, _ = conn.ExecContext(rbCtx, "ROLLBACK")
		}
	}()
	if err := fn(conn); err != nil {
		return err, sqliteBusy(err)
	}
	// A caller that goes away now must not turn a saved change into an error,
	// or it would never be published.
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "COMMIT"); err != nil {
		return err, false
	}
	committed = true
	return nil, false
}

// Read runs fn inside a consistent read-only transaction snapshot.
func (s *Store) Read(ctx context.Context, fn func(ports.ReadTx) error) error {
	tx, err := s.db.BeginTx(ctx, s.readOptions)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(txScope{q: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

type txScope struct {
	q queryer
}

func (s txScope) Tickers() ports.TickerRepository             { return tickerRepo{q: s.q} }
func (s txScope) Topics() ports.TopicRepository               { return topicRepo{q: s.q} }
func (s txScope) Notifications() ports.NotificationRepository { return notificationRepo{q: s.q} }
func (s txScope) Progress() ports.ProgressRepository          { return progressRepo{q: s.q} }
func (s txScope) Decisions() ports.DecisionRepository         { return decisionRepo{q: s.q} }
func (s txScope) Feed() ports.FeedRepository                  { return feedRepo{q: s.q} }
func (s txScope) Admin() ports.AdminRepository                { return adminRepo{q: s.q} }
func (s txScope) Appearance() ports.AppearanceRepository      { return appearanceRepo{q: s.q} }
func (s txScope) Devices() ports.DeviceRepository             { return deviceRepo{q: s.q} }
func (s txScope) Push() ports.PushRepository                  { return pushRepo{q: s.q} }

func (s txScope) HistoryWriter() ports.HistoryWriter { return feedRepo{q: s.q} }

func mapErr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return entities.ErrNotFound
	}
	if errors.Is(err, errRowNotUpdated) {
		return entities.ErrConflict
	}
	return err
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func placeholders(count int) string {
	if count <= 0 {
		return "()"
	}
	return "(" + strings.Repeat("?,", count-1) + "?)"
}

func hasSQLStatement(segment string) bool {
	for line := range strings.SplitSeq(segment, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "--") {
			return true
		}
	}
	return false
}

func execStatements(ctx context.Context, db execer, source string) error {
	for statement := range strings.SplitSeq(source, "\n-- next statement\n") {
		if !hasSQLStatement(statement) {
			continue
		}
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func queryStrings(ctx context.Context, q queryer, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func sqliteBusy(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && coded.Code()&0xff == 5
}

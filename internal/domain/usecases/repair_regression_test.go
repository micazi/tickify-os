package usecases_test

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

type writeOverride struct {
	ports.TransactionRunner
	write func(context.Context, func(ports.WriteTx) error) error
}

func (r writeOverride) Write(ctx context.Context, fn func(ports.WriteTx) error) error {
	return r.write(ctx, fn)
}

func TestKeyedTickTransactionErrors(t *testing.T) {
	ctx := context.Background()
	infra := errors.New("test infrastructure failure")
	type operation func(*usecases.Bundle, string) error
	operations := map[string]operation{
		"notification write": func(b *usecases.Bundle, key string) error {
			_, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Hello"})
			return err
		},
		"progress read": func(b *usecases.Bundle, key string) error {
			_, err := b.Progress.Get(ctx, key, "missing")
			return err
		},
	}
	for name, run := range operations {
		t.Run(name, func(t *testing.T) {
			tx := newFakeTxRunner()
			pub := &fakePublisher{}
			b := usecases.New(tx, usecases.WithEventPublisher(pub))
			tx.beginErr = infra
			if err := run(b, ""); err != entities.ErrTickerKeyRequired {
				t.Fatalf("missing key before broken runner: %v", err)
			}
			if err := run(b, "key"); !errors.Is(err, entities.ErrKeyLookup) || !errors.Is(err, infra) {
				t.Fatalf("begin error chain: %v", err)
			}
			tx.beginErr = nil
			tx.lookupErr = infra
			if err := run(b, "key"); !errors.Is(err, entities.ErrKeyLookup) || !errors.Is(err, infra) {
				t.Fatalf("lookup error chain: %v", err)
			}
			tx.lookupErr = entities.ErrNotFound
			if err := run(b, "key"); err != entities.ErrInvalidTickerKey {
				t.Fatalf("missing digest: %v", err)
			}
			tx.lookupErr = nil
			tx.digests[entities.TickerKeyDigest("key")] = "ticker"
			for _, allowed := range [][]entities.TickType{entities.TickerTypes(), {entities.TickDecision}} {
				tx.tickers["ticker"] = entities.Ticker{ID: "ticker", RevokedAt: "2026-11-28T00:00:00Z", AllowedTypes: allowed}
				if err := run(b, "key"); err != entities.ErrInvalidTickerKey {
					t.Fatalf("revoked key with allowed types %v: %v", allowed, err)
				}
			}
			tx.tickers["ticker"] = entities.Ticker{ID: "ticker", AllowedTypes: []entities.TickType{entities.TickDecision}}
			if err := run(b, "key"); err != entities.ErrTickerTypeForbidden {
				t.Fatalf("disallowed kind: %v", err)
			}
			if tx.seq != 0 || len(pub.events) != 0 {
				t.Fatalf("authorization failure reached the write: sequence=%d events=%d", tx.seq, len(pub.events))
			}
			tx.tickers["ticker"] = entities.Ticker{ID: "ticker", AllowedTypes: entities.TickerTypes()}
			tx.notifyErr = infra
			want := infra
			if name == "progress read" {
				want = entities.ErrNotFound
			}
			if err := run(b, "key"); err != want || len(pub.events) != 0 {
				t.Fatalf("operation error=%v, want %v, publications=%d", err, want, len(pub.events))
			}
		})
	}
}

func TestNotificationWriteRetryAndCommitErrors(t *testing.T) {
	for _, stage := range []string{"retry commits", "later begin fails", "commit fails"} {
		t.Run(stage, func(t *testing.T) {
			ctx := context.Background()
			pub := &fakePublisher{}
			retryErr := errors.New("test retryable statement failure")
			finalErr := errors.New("test runner failure")
			setup := func(id string) *fakeTxRunner {
				tx := newFakeTxRunner()
				tx.tickers[id] = entities.Ticker{ID: id, AllowedTypes: []entities.TickType{entities.TickNotification}}
				tx.digests[entities.TickerKeyDigest("key")] = id
				return tx
			}
			discarded, committed := setup("discarded"), setup("committed")
			discarded.notifyErr = retryErr
			runner := writeOverride{TransactionRunner: committed, write: func(ctx context.Context, fn func(ports.WriteTx) error) error {
				if stage != "commit fails" {
					if err := discarded.Write(ctx, fn); err != retryErr || discarded.seq != 1 || len(pub.events) != 0 {
						t.Fatalf("first attempt: err=%v sequence=%d events=%d", err, discarded.seq, len(pub.events))
					}
				}
				if stage == "later begin fails" {
					return finalErr
				}
				if err := committed.Write(ctx, fn); err != nil {
					t.Fatalf("successful callback: %v", err)
				}
				if len(pub.events) != 0 {
					t.Fatal("published before the runner returned")
				}
				if stage == "commit fails" {
					return finalErr
				}
				return nil
			}}
			b := usecases.New(runner, usecases.WithEventPublisher(pub))
			tick, err := b.Notifications.Create(ctx, "key", entities.Content{Title: "Build finished"})
			if stage == "retry commits" {
				if err != nil || tick.TickerID != "committed" || discarded.lookups != 1 || committed.lookups != 1 ||
					committed.seq != 1 || len(pub.events) != 1 || !reflect.DeepEqual(pub.events[0], tick) {
					t.Fatalf("retry: err=%v tick=%+v lookups=%d/%d publications=%d", err, tick, discarded.lookups, committed.lookups, len(pub.events))
				}
			} else if err != finalErr || len(pub.events) != 0 {
				t.Fatalf("runner error=%v, publications=%d", err, len(pub.events))
			}
		})
	}
}

type decisionSignalSpy struct {
	fakePublisher
	notified []string
}

func (*decisionSignalSpy) Subscribe(string) (<-chan struct{}, func()) {
	return nil, func() {}
}

func (s *decisionSignalSpy) Notify(id string) {
	s.notified = append(s.notified, id)
}

func TestDecisionResolutionAuditAndCommitSignals(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	tx := newFakeTxRunner()
	signals := &decisionSignalSpy{}
	commitErr := errors.New("test commit failure")
	failCommit := false
	runner := writeOverride{TransactionRunner: tx, write: func(ctx context.Context, fn func(ports.WriteTx) error) error {
		if !failCommit {
			return tx.Write(ctx, fn)
		}
		attempt := *tx
		attempt.ticks = maps.Clone(tx.ticks)
		if err := attempt.Write(ctx, fn); err != nil {
			t.Fatalf("callback failed before commit: %v", err)
		}
		if len(attempt.resolveEvents) != 1 || attempt.seq != tx.seq+1 {
			t.Fatal("callback did not persist a resolution in the failed transaction")
		}
		return commitErr
	}}
	b := usecases.New(runner, usecases.WithClock(func() time.Time { return now }),
		usecases.WithEventPublisher(signals), usecases.WithDecisionWaiter(signals))
	_, key, err := b.Tickers.Create(ctx, "Deploy", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := now.Add(time.Minute).Format(time.RFC3339Nano)
	input := entities.DecisionInput{
		RequestID: "audit", Title: "Deploy?", DeadlineAt: &deadline,
		Options: []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
	}
	original, _, err := b.Decisions.Create(ctx, key, input, false)
	if err != nil || original.Decision == nil || len(original.Decision.Audit) != 1 {
		t.Fatalf("create: %+v, %v", original, err)
	}
	signals.events = nil
	now = now.Add(time.Second)
	failCommit = true
	if _, err := b.Decisions.Respond(ctx, original.ID, "yes", "admin"); err != commitErr {
		t.Fatalf("commit error: %v", err)
	}
	if len(signals.events) != 0 || len(signals.notified) != 0 || !reflect.DeepEqual(tx.ticks[original.ID], original) {
		t.Fatal("commit failure changed state or emitted realtime signals")
	}
	failCommit = false
	resolved, err := b.Decisions.Respond(ctx, original.ID, "yes", "admin")
	if err != nil {
		t.Fatal(err)
	}
	option := "yes"
	want := entities.DecisionAuditEvent{Event: "chosen", Actor: "admin", OptionID: &option, At: now.Format(time.RFC3339Nano)}
	audit := resolved.Decision.Audit
	if len(tx.resolveEvents) != 1 || !reflect.DeepEqual(tx.resolveEvents[0], want) ||
		len(audit) != 2 || !reflect.DeepEqual(audit[0], original.Decision.Audit[0]) || !reflect.DeepEqual(audit[1], want) {
		t.Fatalf("audit argument=%+v, snapshot audit=%+v", tx.resolveEvents, audit)
	}
	if resolved.EventSequence != original.EventSequence+1 || !reflect.DeepEqual(tx.ticks[original.ID], resolved) ||
		len(signals.events) != 1 || !reflect.DeepEqual(signals.events[0], resolved) || !slices.Equal(signals.notified, []string{original.ID}) {
		t.Fatal("clean retry should commit and emit one matching snapshot and wakeup")
	}
}

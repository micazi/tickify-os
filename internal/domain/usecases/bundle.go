package usecases

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// Option configures optional dependencies on a usecases.Bundle.
type Option func(*options)

type options struct {
	clock               ports.Clock
	publisher           ports.EventPublisher
	historyPublisher    ports.HistoryPublisher
	waiter              ports.DecisionWaiter
	shutdownCh          <-chan struct{}
	secretKey           string
	adminLoginRateLimit bool
	pushGateway         ports.PushGateway
	relayURL            string
}

// WithPushGateway sets the outbound push relay client.
func WithPushGateway(gateway ports.PushGateway) Option {
	return func(o *options) { o.pushGateway = gateway }
}

// WithRelayURL overrides the push relay base URL (PUSH_RELAY_URL).
func WithRelayURL(url string) Option {
	return func(o *options) { o.relayURL = url }
}

// WithClock overrides the time source used by use cases.
func WithClock(clock ports.Clock) Option {
	return func(o *options) {
		if clock != nil {
			o.clock = clock
		}
	}
}

// WithEventPublisher sets the post-commit Tick event publisher.
func WithEventPublisher(publisher ports.EventPublisher) Option {
	return func(o *options) { o.publisher = publisher }
}

// WithHistoryPublisher publishes committed History visibility revisions.
func WithHistoryPublisher(publisher ports.HistoryPublisher) Option {
	return func(o *options) { o.historyPublisher = publisher }
}

// WithDecisionWaiter sets the instant wakeup coordinator for awaiting Decisions.
func WithDecisionWaiter(waiter ports.DecisionWaiter) Option {
	return func(o *options) { o.waiter = waiter }
}

// WithShutdownChannel sets a channel closed when the host begins graceful shutdown.
func WithShutdownChannel(ch <-chan struct{}) Option {
	return func(o *options) { o.shutdownCh = ch }
}

// WithSecretKey supplies the configured secret for admin authentication.
func WithSecretKey(secretKey string) Option {
	return func(o *options) { o.secretKey = secretKey }
}

// WithAdminLoginRateLimit enables or disables in-memory rate limiting on admin login attempts.
func WithAdminLoginRateLimit(enabled bool) Option {
	return func(o *options) { o.adminLoginRateLimit = enabled }
}

// Bundle groups all domain use cases.
type Bundle struct {
	Tickers       *TickerUseCases
	Topics        *TopicUseCases
	Notifications *NotificationUseCases
	Progress      *ProgressUseCases
	Decisions     *DecisionUseCases
	Feed          *FeedUseCases
	Admin         *AdminUseCases
	Appearance    *AppearanceUseCases
	Devices       *DeviceUseCases
	Push          *PushUseCases
	// DeadlinesChanged receives after a committed change that may have moved a
	// Decision or Progress deadline. Signals coalesce, so look for the next
	// deadline after receiving.
	DeadlinesChanged <-chan struct{}
}

// New constructs a Bundle bound to txRunner.
func New(txRunner ports.TransactionRunner, opts ...Option) *Bundle {
	cfg := options{
		clock:               time.Now,
		adminLoginRateLimit: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	push := newPushUseCases(txRunner, cfg.clock, cfg.secretKey, cfg.pushGateway, cfg.relayURL)
	deadlines := make(chan struct{}, 1)
	fanout := fanoutPublisher{first: cfg.publisher, deadlines: deadlines}
	if cfg.pushGateway != nil {
		// Committed Ticks also reach the push worker (alert rules, non-blocking).
		fanout.push = push
	}
	cfg.publisher = fanout
	decisions := &DecisionUseCases{
		txRunner:   txRunner,
		clock:      cfg.clock,
		publisher:  cfg.publisher,
		waiter:     cfg.waiter,
		shutdownCh: cfg.shutdownCh,
	}
	return &Bundle{
		Tickers:       &TickerUseCases{txRunner: txRunner, clock: cfg.clock},
		Topics:        &TopicUseCases{txRunner: txRunner, clock: cfg.clock},
		Notifications: &NotificationUseCases{txRunner: txRunner, clock: cfg.clock, publisher: cfg.publisher},
		Progress:      &ProgressUseCases{txRunner: txRunner, clock: cfg.clock, publisher: cfg.publisher},
		Decisions:     decisions,
		Feed:          &FeedUseCases{txRunner: txRunner, clock: cfg.clock, decisions: decisions, historyPublisher: cfg.historyPublisher, secretKey: cfg.secretKey},
		Admin:         &AdminUseCases{txRunner: txRunner, clock: cfg.clock, secretKey: cfg.secretKey, disableLoginRateLimit: !cfg.adminLoginRateLimit},
		Appearance:    &AppearanceUseCases{txRunner: txRunner},
		Devices:       &DeviceUseCases{txRunner: txRunner, clock: cfg.clock, secretKey: cfg.secretKey},
		Push:          push,

		DeadlinesChanged: deadlines,
	}
}

func authorizeTicker(ctx context.Context, repos ports.ReadTx, key string, kind entities.TickType) (entities.Ticker, error) {
	if key == "" {
		return entities.Ticker{}, entities.ErrTickerKeyRequired
	}
	ticker, err := repos.Tickers().FindByKeyDigest(ctx, entities.TickerKeyDigest(key))
	if errors.Is(err, entities.ErrNotFound) || errors.Is(err, entities.ErrInvalidTickerKey) {
		return entities.Ticker{}, entities.ErrInvalidTickerKey
	}
	if err != nil {
		return entities.Ticker{}, fmt.Errorf("%w: %w", entities.ErrKeyLookup, err)
	}
	if ticker.RevokedAt != "" {
		return entities.Ticker{}, entities.ErrInvalidTickerKey
	}
	if !ticker.AllowsType(kind) {
		return entities.Ticker{}, entities.ErrTickerTypeForbidden
	}
	return ticker, nil
}

func withTickerWrite(ctx context.Context, runner ports.TransactionRunner, key string, kind entities.TickType, fn func(ports.WriteTx, entities.Ticker) error) error {
	return withTickerTx(ctx, runner.Write, key, kind, fn)
}

func withTickerRead(ctx context.Context, runner ports.TransactionRunner, key string, kind entities.TickType, fn func(ports.ReadTx, entities.Ticker) error) error {
	return withTickerTx(ctx, runner.Read, key, kind, fn)
}

func withTickerTx[T ports.ReadTx](ctx context.Context, run func(context.Context, func(T) error) error, key string, kind entities.TickType, fn func(T, entities.Ticker) error) error {
	if key == "" {
		return entities.ErrTickerKeyRequired
	}
	started := false
	err := run(ctx, func(tx T) error {
		started = true
		ticker, err := authorizeTicker(ctx, tx, key, kind)
		if err != nil {
			return err
		}
		return fn(tx, ticker)
	})
	// Once any attempt entered the callback, the runner's error has no
	// reliable stage information, including when a later retry fails to begin.
	if err != nil && !started {
		return fmt.Errorf("%w: %w", entities.ErrKeyLookup, err)
	}
	return err
}

type fanoutPublisher struct {
	first     ports.EventPublisher
	push      *PushUseCases
	deadlines chan<- struct{}
}

func (f fanoutPublisher) Publish(tick entities.Tick) {
	if f.first != nil {
		f.first.Publish(tick)
	}
	if tick.Type == entities.TickDecision || tick.Type == entities.TickProgress {
		select {
		case f.deadlines <- struct{}{}:
		default:
		}
	}
	if f.push != nil {
		f.push.Publish(tick)
	}
}

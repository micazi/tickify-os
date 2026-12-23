package usecases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// DecisionUseCases orchestrates Decision Tick creation, resolution, expiry, and await.
type DecisionUseCases struct {
	txRunner   ports.TransactionRunner
	clock      ports.Clock
	publisher  ports.EventPublisher
	waiter     ports.DecisionWaiter
	shutdownCh <-chan struct{}
}

type canonicalDecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type canonicalDecisionInput struct {
	RequestID      string                    `json:"request_id"`
	Title          string                    `json:"title"`
	Message        string                    `json:"message,omitempty"`
	ImageURL       string                    `json:"image_url,omitempty"`
	Priority       string                    `json:"priority,omitempty"`
	Topics         []string                  `json:"topics,omitempty"`
	URL            string                    `json:"url,omitempty"`
	Options        []canonicalDecisionOption `json:"options"`
	DefaultOption  *string                   `json:"default_option,omitempty"`
	TimeoutSeconds *int64                    `json:"timeout_seconds,omitempty"`
	DeadlineAt     *string                   `json:"deadline_at,omitempty"`
}

func hashDecisionInput(r entities.DecisionInput, await bool) (string, error) {
	opts := make([]canonicalDecisionOption, len(r.Options))
	for i, o := range r.Options {
		opts[i] = canonicalDecisionOption{ID: o.ID, Label: o.Label}
	}
	if r.Options == nil {
		opts = nil
	}
	raw, err := json.Marshal(struct {
		Await   bool
		Request canonicalDecisionInput
	}{
		Await: await,
		Request: canonicalDecisionInput{
			RequestID:      r.RequestID,
			Title:          r.Title,
			Message:        r.Message,
			ImageURL:       r.ImageURL,
			Priority:       string(r.Priority),
			Topics:         r.Topics,
			URL:            r.URL,
			Options:        opts,
			DefaultOption:  r.DefaultOption,
			TimeoutSeconds: r.TimeoutSeconds,
			DeadlineAt:     r.DeadlineAt,
		},
	})
	if err != nil {
		return "", err
	}
	return entities.TickerKeyDigest(string(raw)), nil
}

// Create authorizes the Ticker Key, checks request_id idempotency, and persists a new Decision.
func (uc *DecisionUseCases) Create(ctx context.Context, key string, input entities.DecisionInput, await bool) (entities.Tick, bool, error) {
	if key == "" {
		return entities.Tick{}, false, entities.ErrTickerKeyRequired
	}
	var (
		tick    entities.Tick
		created bool
	)
	started := false
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		started = true
		ticker, err := authorizeTicker(ctx, tx, key, entities.TickDecision)
		if err != nil {
			return err
		}
		now := uc.clock()
		candidate, err := ValidateDecisionInput(input, await, now)
		if err != nil {
			return err
		}
		candidate.TickerID = ticker.ID
		candidate.TickerName = ticker.Name
		hash, err := hashDecisionInput(input, await)
		if err != nil {
			return err
		}
		existingID, existingHash, err := tx.Decisions().FindByRequestID(ctx, ticker.ID, input.RequestID)
		if err == nil {
			if existingHash != hash {
				return entities.ErrConflict
			}
			tick, err = tx.Decisions().FindByID(ctx, existingID, ticker.ID)
			return err
		}
		if !errors.Is(err, entities.ErrNotFound) {
			return err
		}
		canonicalTopics, err := resolveTickTopics(ctx, tx, ticker, candidate.Topics)
		if err != nil {
			return err
		}
		candidate.Topics = canonicalTopics
		if err := ValidateNewDecisionDeadline(candidate.Decision, now); err != nil {
			return err
		}
		tick, err = tx.Decisions().Insert(ctx, candidate, hash, now)
		if err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		if !started {
			return entities.Tick{}, false, fmt.Errorf("%w: %w", entities.ErrKeyLookup, err)
		}
		return entities.Tick{}, false, err
	}
	if created && uc.publisher != nil {
		uc.publisher.Publish(tick)
	}
	return tick, created, nil
}

// Get retrieves an owned Decision Tick and enforces deadline expiry if needed.
func (uc *DecisionUseCases) Get(ctx context.Context, key, id string) (entities.Tick, error) {
	if key == "" {
		return entities.Tick{}, entities.ErrTickerKeyRequired
	}
	var tick entities.Tick
	started := false
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		started = true
		ticker, err := authorizeTicker(ctx, r, key, entities.TickDecision)
		if err != nil {
			return err
		}
		tick, err = r.Decisions().FindByID(ctx, id, ticker.ID)
		return err
	})
	if err != nil {
		if !started {
			return entities.Tick{}, fmt.Errorf("%w: %w", entities.ErrKeyLookup, err)
		}
		return entities.Tick{}, err
	}
	return uc.Refresh(ctx, tick)
}

// Cancel explicitly cancels an awaiting Decision owned by the Ticker Key.
func (uc *DecisionUseCases) Cancel(ctx context.Context, key, id string) (entities.Tick, error) {
	if key == "" {
		return entities.Tick{}, entities.ErrTickerKeyRequired
	}
	return uc.resolve(ctx, key, id, entities.DecisionCancelled, "", "ticker", "explicit_cancellation")
}

// Respond records an operator's option selection on an awaiting Decision.
func (uc *DecisionUseCases) Respond(ctx context.Context, id, option, actor string) (entities.Tick, error) {
	return uc.resolve(ctx, "", id, entities.DecisionChosen, option, actor, "human_choice")
}

// Refresh resolves an already-loaded Decision to timed_out if its deadline elapsed.
func (uc *DecisionUseCases) Refresh(ctx context.Context, tick entities.Tick) (entities.Tick, error) {
	if tick.Decision == nil {
		return tick, entities.InvalidInput("a Decision Tick is required")
	}
	if tick.Decision.Status != entities.DecisionAwaiting {
		return tick, nil
	}
	reached, err := DecisionDeadlineReached(tick.Decision.DeadlineAt, uc.clock())
	if err != nil || !reached {
		return tick, err
	}
	resolved, err := uc.resolve(ctx, "", tick.ID, entities.DecisionTimedOut, "", "system", "deadline_reached")
	if err != nil {
		if errors.Is(err, entities.ErrConflict) {
			latest, readErr := uc.getByID(ctx, tick.ID, tick.TickerID)
			if readErr == nil {
				return latest, nil
			}
			return tick, nil
		}
		return tick, err
	}
	return resolved, nil
}

// ExpirePending resolves all awaiting Decisions whose deadline has elapsed.
func (uc *DecisionUseCases) ExpirePending(ctx context.Context) error {
	var awaiting []ports.AwaitingDecision
	if err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var err error
		awaiting, err = r.Decisions().ListAwaitingDeadlines(ctx)
		return err
	}); err != nil {
		return err
	}
	now := uc.clock()
	for _, item := range awaiting {
		// An unreadable deadline must not keep the others from expiring; the
		// scheduler reports it.
		reached, err := DecisionDeadlineReached(item.DeadlineAt, now)
		if err != nil || !reached {
			continue
		}
		_, err = uc.resolve(ctx, "", item.ID, entities.DecisionTimedOut, "", "system", "deadline_reached")
		if errors.Is(err, entities.ErrConflict) {
			continue
		}
		if err != nil {
			return fmt.Errorf("expire Decision: %w", err)
		}
	}
	return nil
}

// Wait blocks until an awaiting Decision resolves, times out, the client disconnects,
// or the host signals graceful shutdown.
func (uc *DecisionUseCases) Wait(ctx context.Context, id, owner string) (entities.Tick, error) {
	if owner == "" {
		return entities.Tick{}, entities.InvalidInput("an authorized Ticker ID is required")
	}

	var resolvedCh <-chan struct{}
	if uc.waiter != nil {
		var unsub func()
		resolvedCh, unsub = uc.waiter.Subscribe(id)
		defer unsub()
	}

	for {
		select {
		case <-uc.shutdownCh:
			return entities.Tick{}, entities.ErrServerShuttingDown
		default:
		}

		if ctx.Err() != nil {
			return uc.cancelOnDisconnect(ctx, id, owner)
		}

		tick, err := uc.getByID(ctx, id, owner)
		if err != nil {
			if ctx.Err() != nil {
				return uc.cancelOnDisconnect(ctx, id, owner)
			}
			return tick, err
		}
		if tick.Decision.Status != entities.DecisionAwaiting {
			return tick, nil
		}

		now := uc.clock()
		deadline, deadlineErr := time.Parse(time.RFC3339Nano, tick.Decision.DeadlineAt)
		if deadlineErr != nil || !now.Before(deadline) {
			resolved, resErr := uc.resolve(ctx, "", id, entities.DecisionTimedOut, "", "system", "deadline_reached")
			if resErr == nil {
				return resolved, nil
			}
			if !errors.Is(resErr, entities.ErrConflict) && ctx.Err() == nil {
				return resolved, resErr
			}
			continue
		}

		timer := time.NewTimer(deadline.Sub(now))
		select {
		case <-uc.shutdownCh:
			timer.Stop()
			return entities.Tick{}, entities.ErrServerShuttingDown
		case <-ctx.Done():
			timer.Stop()
			return uc.cancelOnDisconnect(ctx, id, owner)
		case <-resolvedCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (uc *DecisionUseCases) cancelOnDisconnect(ctx context.Context, id, owner string) (entities.Tick, error) {
	select {
	case <-uc.shutdownCh:
		return entities.Tick{}, entities.ErrServerShuttingDown
	default:
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = uc.resolve(cleanup, "", id, entities.DecisionCancelled, "", "system", "client_disconnected")
	return entities.Tick{}, ctx.Err()
}

func (uc *DecisionUseCases) getByID(ctx context.Context, id, owner string) (entities.Tick, error) {
	var tick entities.Tick
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var err error
		tick, err = r.Decisions().FindByID(ctx, id, owner)
		return err
	})
	return tick, err
}

func (uc *DecisionUseCases) resolve(ctx context.Context, key, id string, status entities.DecisionStatus, option, actor, reason string) (entities.Tick, error) {
	var (
		tick         entities.Tick
		mutated      bool
		lateConflict bool
	)
	started := false
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		started = true
		owner := ""
		if key != "" {
			ticker, err := authorizeTicker(ctx, tx, key, entities.TickDecision)
			if err != nil {
				return err
			}
			owner = ticker.ID
		}
		loaded, err := tx.Decisions().FindByID(ctx, id, owner)
		if err != nil {
			return err
		}
		now := uc.clock()
		resolution, err := ResolveDecision(loaded.Decision, status, option, actor, reason, now)
		if err != nil {
			return err
		}
		ApplyDecisionResolution(loaded.Decision, resolution)
		audit := loaded.Decision.Audit
		updated, err := tx.Decisions().Resolve(ctx, loaded, audit[len(audit)-1], now)
		if err != nil {
			return err
		}
		tick = updated
		mutated = true
		lateConflict = resolution.Late
		return nil
	})
	if err != nil {
		if key != "" && !started {
			return entities.Tick{}, fmt.Errorf("%w: %w", entities.ErrKeyLookup, err)
		}
		return entities.Tick{}, err
	}
	if mutated {
		if uc.publisher != nil {
			uc.publisher.Publish(tick)
		}
		if uc.waiter != nil {
			uc.waiter.Notify(tick.ID)
		}
	}
	if lateConflict {
		return tick, entities.ErrConflict
	}
	return tick, nil
}

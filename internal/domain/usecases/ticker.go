package usecases

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// TickerUseCases manages sending-app registrations and Ticker Keys.
type TickerUseCases struct {
	txRunner ports.TransactionRunner
	clock    ports.Clock
}

// Create registers a new Ticker and returns the plaintext key once.
func (uc *TickerUseCases) Create(ctx context.Context, name, description string, allowed []entities.TickType) (entities.Ticker, string, error) {
	return uc.CreateWithTopics(ctx, name, description, allowed, nil, nil)
}

// CreateWithTopics registers a new Ticker with optional topic allowlist restrictions and returns the plaintext key once.
func (uc *TickerUseCases) CreateWithTopics(ctx context.Context, name, description string, allowed []entities.TickType, topicsRestricted *bool, allowedTopics []string) (entities.Ticker, string, error) {
	cleanName, cleanDesc, cleanAllowed, err := ValidateTickerInput(name, description, allowed)
	if err != nil {
		return entities.Ticker{}, "", err
	}
	restricted := len(allowedTopics) > 0
	if topicsRestricted != nil {
		restricted = *topicsRestricted
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return entities.Ticker{}, "", err
	}
	key := "tk_live_" + base64.RawURLEncoding.EncodeToString(random[:])
	digest := entities.TickerKeyDigest(key)
	now := uc.clock().UTC().Format(time.RFC3339Nano)

	var saved entities.Ticker
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		resolvedRestricted, canonicalTopics, topicErr := resolveAllowedTopics(ctx, tx, restricted, allowedTopics)
		if topicErr != nil {
			return topicErr
		}
		var insertErr error
		saved, insertErr = tx.Tickers().Insert(ctx, entities.Ticker{
			Name:             cleanName,
			Description:      cleanDesc,
			KeyPrefix:        key[:16],
			CreatedAt:        now,
			AllowedTypes:     cleanAllowed,
			TopicsRestricted: resolvedRestricted,
			AllowedTopics:    canonicalTopics,
		}, digest)
		return insertErr
	})
	if err != nil {
		return entities.Ticker{}, "", err
	}
	return saved, key, nil
}

// UpdateTopics updates the topic allowlist of an active Ticker.
func (uc *TickerUseCases) UpdateTopics(ctx context.Context, id string, restricted bool, allowedTopics []string) (entities.Ticker, bool, error) {
	var (
		updated entities.Ticker
		found   bool
	)
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		current, err := tx.Tickers().FindByID(ctx, id)
		if err != nil {
			if errors.Is(err, entities.ErrNotFound) {
				return nil
			}
			return err
		}
		found = true
		if current.RevokedAt != "" {
			return entities.Conflict("cannot update topics of a revoked Ticker")
		}
		resolvedRestricted, canonicalTopics, topicErr := resolveAllowedTopics(ctx, tx, restricted, allowedTopics)
		if topicErr != nil {
			return topicErr
		}
		updated, err = tx.Tickers().UpdateTopics(ctx, id, resolvedRestricted, canonicalTopics)
		return err
	})
	return updated, found, err
}

// List returns all registered Tickers without exposing key hashes.
func (uc *TickerUseCases) List(ctx context.Context) ([]entities.Ticker, error) {
	var tickers []entities.Ticker
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var listErr error
		tickers, listErr = r.Tickers().List(ctx)
		return listErr
	})
	return tickers, err
}

// Revoke revokes an active Ticker by ID, returning false if not found or already revoked.
func (uc *TickerUseCases) Revoke(ctx context.Context, id string) (bool, error) {
	var revoked bool
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var revokeErr error
		revoked, revokeErr = tx.Tickers().Revoke(ctx, id, uc.clock())
		return revokeErr
	})
	return revoked, err
}

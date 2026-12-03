package usecases

import (
	"context"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// NotificationUseCases handles immutable Notification Tick creation.
type NotificationUseCases struct {
	txRunner  ports.TransactionRunner
	clock     ports.Clock
	publisher ports.EventPublisher
}

// Create authorizes the Ticker Key, validates content, persists the Notification
// atomically in one transaction, and publishes only after commit.
func (uc *NotificationUseCases) Create(ctx context.Context, key string, content entities.Content) (entities.Tick, error) {
	var saved entities.Tick
	err := withTickerWrite(ctx, uc.txRunner, key, entities.TickNotification, func(tx ports.WriteTx, ticker entities.Ticker) error {
		if err := ValidateContent(&content); err != nil {
			return err
		}
		canonicalTopics, err := resolveTickTopics(ctx, tx, ticker, content.Topics)
		if err != nil {
			return err
		}
		var insertErr error
		saved, insertErr = tx.Notifications().Insert(ctx, entities.Tick{
			TickerID:   ticker.ID,
			TickerName: ticker.Name,
			Type:       entities.TickNotification,
			Title:      content.Title,
			Message:    content.Message,
			ImageURL:   content.ImageURL,
			Priority:   content.Priority,
			Topics:     canonicalTopics,
			URL:        content.URL,
		}, uc.clock())
		return insertErr
	})
	if err != nil {
		return entities.Tick{}, err
	}
	if uc.publisher != nil {
		uc.publisher.Publish(saved)
	}
	return saved, nil
}

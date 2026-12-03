package usecases

import (
	"context"
	"fmt"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// FeedUseCases serves paginated feed snapshots.
type FeedUseCases struct {
	txRunner         ports.TransactionRunner
	historyPublisher ports.HistoryPublisher
	secretKey        string
	clock            ports.Clock
	decisions        *DecisionUseCases
}

// List validates feed parameters, expires pending Decisions on first-page loads, and returns the paginated feed.
func (uc *FeedUseCases) List(ctx context.Context, params entities.FeedParams, timeZone string) (entities.FeedPage, error) {
	if timeZone == "" {
		timeZone = "UTC"
	}
	location := time.UTC
	if params.From != "" || params.To != "" {
		var err error
		location, err = time.LoadLocation(timeZone)
		if err != nil {
			return entities.FeedPage{}, fmt.Errorf("could not load account time zone: %w", err)
		}
	}
	query, err := BuildFeedQuery(params, location)
	if err != nil {
		return entities.FeedPage{}, err
	}
	if query.Limit == 0 {
		query.Limit = 30
	}
	if query.Cursor == nil && uc.decisions != nil {
		if err := uc.decisions.ExpirePending(ctx); err != nil {
			return entities.FeedPage{}, err
		}
	}
	failedCutoff := uc.historyFailedCutoff()
	var (
		page    entities.FeedPage
		nextPos *entities.FeedPosition
	)
	err = uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var queryErr error
		page, nextPos, queryErr = r.Feed().QueryFeed(ctx, query, failedCutoff)
		return queryErr
	})
	if err != nil {
		return entities.FeedPage{}, err
	}
	if nextPos != nil {
		cursor, err := EncodeFeedCursor(query.FilterKey, *nextPos)
		if err != nil {
			return entities.FeedPage{}, err
		}
		page.NextCursor = cursor
	}
	page.TimeZone = timeZone
	return page, nil
}

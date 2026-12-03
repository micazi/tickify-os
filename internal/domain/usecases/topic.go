package usecases

import (
	"context"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// TopicUseCases manages administrator-curated Topics.
type TopicUseCases struct {
	txRunner ports.TransactionRunner
	clock    ports.Clock
}

// Create validates and inserts a new immutable Topic.
func (uc *TopicUseCases) Create(ctx context.Context, name, description string) (entities.Topic, error) {
	cleanName, cleanDesc, err := ValidateTopicInput(name, description)
	if err != nil {
		return entities.Topic{}, err
	}
	now := uc.clock().UTC().Format(time.RFC3339Nano)
	var saved entities.Topic
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var insertErr error
		saved, insertErr = tx.Topics().Insert(ctx, entities.Topic{
			Name:        cleanName,
			Description: cleanDesc,
			CreatedAt:   now,
		})
		return insertErr
	})
	if err != nil {
		return entities.Topic{}, err
	}
	return saved, nil
}

// List returns all managed Topics ordered case-insensitively by name.
func (uc *TopicUseCases) List(ctx context.Context) ([]entities.Topic, error) {
	var topics []entities.Topic
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var listErr error
		topics, listErr = r.Topics().List(ctx)
		return listErr
	})
	return topics, err
}

// Delete removes a Topic by case-insensitive name, returning false if not found.
func (uc *TopicUseCases) Delete(ctx context.Context, name string) (bool, error) {
	trimmed := strings.TrimSpace(name)
	if !validTopicName(trimmed) {
		return false, nil
	}
	var deleted bool
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var delErr error
		deleted, delErr = tx.Topics().Delete(ctx, trimmed)
		return delErr
	})
	return deleted, err
}

// resolveTickTopics enforces Ticker topic allowlists (first, for probing protection)
// and verifies that every requested topic exists, returning canonical stored Topic names.
func resolveTickTopics(ctx context.Context, tx ports.ReadTx, ticker entities.Ticker, rawTopics []string) ([]string, error) {
	normalized, err := NormalizeTopicNames(rawTopics)
	if err != nil {
		return nil, err
	}
	if ticker.TopicsRestricted {
		if len(normalized) == 0 {
			return nil, entities.ErrTickerTopicForbidden
		}
		for _, candidate := range normalized {
			if !ticker.AllowsTopic(candidate) {
				return nil, entities.ErrTickerTopicForbidden
			}
		}
	}
	if len(normalized) == 0 {
		return []string{}, nil
	}
	found, err := tx.Topics().FindByNames(ctx, normalized)
	if err != nil {
		return nil, err
	}
	byLower := make(map[string]string, len(found))
	for _, topic := range found {
		byLower[strings.ToLower(topic.Name)] = topic.Name
	}
	canonical := make([]string, 0, len(normalized))
	for _, candidate := range normalized {
		stored, ok := byLower[strings.ToLower(candidate)]
		if !ok {
			return nil, entities.InvalidInput("unknown topic: " + candidate)
		}
		canonical = append(canonical, stored)
	}
	return canonical, nil
}

// resolveAllowedTopics validates and canonicalizes a Ticker's configured allowlist.
func resolveAllowedTopics(ctx context.Context, tx ports.ReadTx, restricted bool, rawTopics []string) (bool, []string, error) {
	if len(rawTopics) > 0 && !restricted {
		return false, nil, entities.InvalidInput("allowed_topics must be empty when topics_restricted is false")
	}
	if !restricted {
		return false, []string{}, nil
	}
	if len(rawTopics) == 0 {
		return true, []string{}, nil
	}
	seen := make(map[string]bool, len(rawTopics))
	normalized := make([]string, 0, len(rawTopics))
	for _, raw := range rawTopics {
		trimmed := strings.TrimSpace(raw)
		if !validTopicName(trimmed) {
			return false, nil, entities.InvalidInput("topics must be 1 to 64 valid characters")
		}
		lower := strings.ToLower(trimmed)
		if !seen[lower] {
			seen[lower] = true
			normalized = append(normalized, trimmed)
		}
	}
	found, err := tx.Topics().FindByNames(ctx, normalized)
	if err != nil {
		return false, nil, err
	}
	byLower := make(map[string]string, len(found))
	for _, topic := range found {
		byLower[strings.ToLower(topic.Name)] = topic.Name
	}
	canonical := make([]string, 0, len(normalized))
	for _, candidate := range normalized {
		stored, ok := byLower[strings.ToLower(candidate)]
		if !ok {
			return false, nil, entities.InvalidInput("unknown topic: " + candidate)
		}
		canonical = append(canonical, stored)
	}
	return true, canonical, nil
}

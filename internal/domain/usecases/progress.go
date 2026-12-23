package usecases

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// ProgressUseCases orchestrates Progress Tick lifecycle, children, and expiry.
type ProgressUseCases struct {
	txRunner  ports.TransactionRunner
	clock     ports.Clock
	publisher ports.EventPublisher
}

type canonicalProgressChild struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Message    string   `json:"message,omitempty"`
	ImageURL   string   `json:"image_url,omitempty"`
	Priority   string   `json:"priority,omitempty"`
	RawTotal   *int64   `json:"raw_total,omitempty"`
	Allocation *float64 `json:"allocation,omitempty"`
}

type canonicalProgressInput struct {
	Title                    *string                  `json:"title,omitempty"`
	Message                  *string                  `json:"message,omitempty"`
	ImageURL                 *string                  `json:"image_url,omitempty"`
	Priority                 *string                  `json:"priority,omitempty"`
	Topics                   *[]string                `json:"topics,omitempty"`
	URL                      *string                  `json:"url,omitempty"`
	Sequence                 int64                    `json:"sequence"`
	ProgressType             string                   `json:"progress_type,omitempty"`
	RawTotal                 *int64                   `json:"raw_total,omitempty"`
	RawCurrent               *int64                   `json:"raw_current,omitempty"`
	Percentage               *float64                 `json:"percentage,omitempty"`
	Allocation               *float64                 `json:"allocation,omitempty"`
	Status                   string                   `json:"status,omitempty"`
	InactivityTimeoutSeconds *int64                   `json:"inactivity_timeout_seconds,omitempty"`
	Children                 []canonicalProgressChild `json:"children,omitempty"`
}

func hashProgressInput(r entities.ProgressInput) (string, error) {
	children := make([]canonicalProgressChild, len(r.Children))
	for i, c := range r.Children {
		children[i] = canonicalProgressChild{
			ID:         c.ID,
			Title:      c.Title,
			Message:    c.Message,
			ImageURL:   c.ImageURL,
			Priority:   string(c.Priority),
			RawTotal:   c.RawTotal,
			Allocation: c.Allocation,
		}
	}
	if r.Children == nil {
		children = nil
	}
	var priority *string
	if r.Priority != nil {
		p := string(*r.Priority)
		priority = &p
	}
	raw, err := json.Marshal(canonicalProgressInput{
		Title:                    r.Title,
		Message:                  r.Message,
		ImageURL:                 r.ImageURL,
		Priority:                 priority,
		Topics:                   r.Topics,
		URL:                      r.URL,
		Sequence:                 r.Sequence,
		ProgressType:             string(r.ProgressType),
		RawTotal:                 r.RawTotal,
		RawCurrent:               r.RawCurrent,
		Percentage:               r.Percentage,
		Allocation:               r.Allocation,
		Status:                   string(r.Status),
		InactivityTimeoutSeconds: r.InactivityTimeoutSeconds,
		Children:                 children,
	})
	if err != nil {
		return "", err
	}
	return entities.SHA256Hex(string(raw)), nil
}

// Upsert creates or updates a root or child Progress Tick atomically.
func (uc *ProgressUseCases) Upsert(ctx context.Context, key, externalID string, input entities.ProgressInput) (entities.Tick, bool, error) {
	var (
		result      entities.Tick
		publishTick *entities.Tick
		created     bool
		mutated     bool
	)
	err := withTickerWrite(ctx, uc.txRunner, key, entities.TickProgress, func(tx ports.WriteTx, ticker entities.Ticker) error {
		if err := validateProgressUpdate(externalID, input); err != nil {
			return err
		}
		hash, err := hashProgressInput(input)
		if err != nil {
			return err
		}
		now := uc.clock()
		existing, prevHash, err := tx.Progress().FindByExternalID(ctx, ticker.ID, externalID)
		creating := errors.Is(err, entities.ErrNotFound)
		if err != nil && !creating {
			return err
		}
		if !creating {
			replay, revErr := CheckProgressRevision(existing.Progress, input, prevHash == hash)
			if revErr != nil {
				return revErr
			}
			if replay {
				result = existing
				return nil
			}
		}

		var parent *entities.Tick
		if parts := strings.Split(externalID, "."); len(parts) == 2 {
			root, _, rootErr := tx.Progress().FindByExternalID(ctx, ticker.ID, parts[0])
			if rootErr != nil {
				return rootErr
			}
			parent = &root
			if err := checkProgressParent(root.Progress, creating); err != nil {
				return err
			}
		}

		if creating {
			t, newErr := newProgressTick(ticker, externalID, input, parent, now)
			if newErr != nil {
				return newErr
			}
			if parent == nil {
				canonicalTopics, topicErr := resolveTickTopics(ctx, tx, ticker, t.Topics)
				if topicErr != nil {
					return topicErr
				}
				t.Topics = canonicalTopics
			}
			t, err = tx.Progress().Insert(ctx, t, hash, now)
			if err != nil {
				return err
			}
			if parent == nil && len(input.Children) > 0 {
				if err := checkProgressBundle(t.Progress, len(input.Children)); err != nil {
					return err
				}
				seen := make(map[string]bool, len(input.Children))
				for _, child := range input.Children {
					if err := checkBundledChildID(child.ID, seen); err != nil {
						return err
					}
					seen[child.ID] = true
					def := entities.ProgressInput{
						Title:      strPtr(child.Title),
						Message:    strPtr(child.Message),
						ImageURL:   strPtr(child.ImageURL),
						Priority:   ptr(child.Priority),
						RawTotal:   child.RawTotal,
						Allocation: child.Allocation,
					}
					childTick, childErr := newProgressTick(ticker, externalID+"."+child.ID, def, &t, now)
					if childErr != nil {
						return childErr
					}
					childHash, hashErr := hashProgressInput(def)
					if hashErr != nil {
						return hashErr
					}
					childTick, childErr = tx.Progress().Insert(ctx, childTick, childHash, now)
					if childErr != nil {
						return childErr
					}
					t.Progress.Children = append(t.Progress.Children, childTick)
				}
				if err := AggregateProgress(&t); err != nil {
					return err
				}
				t, err = tx.Progress().Update(ctx, t, hash, now)
				if err != nil {
					return err
				}
			}
			result = t
			created = true
		} else {
			if err := applyProgressUpdate(&existing, input, now); err != nil {
				return err
			}
			existing, err = tx.Progress().Update(ctx, existing, hash, now)
			if err != nil {
				return err
			}
			result = existing
		}

		if parent != nil {
			refreshed, parentHash, loadErr := tx.Progress().FindByID(ctx, parent.ID, true)
			if loadErr != nil {
				return loadErr
			}
			if err := AggregateProgress(&refreshed); err != nil {
				return err
			}
			refreshed.Progress.LastActivityAt = now.UTC().Format(time.RFC3339Nano)
			refreshed, err = tx.Progress().Update(ctx, refreshed, parentHash, now)
			if err != nil {
				return err
			}
			publishTick = &refreshed
		} else if result.Progress.ParentID == nil {
			copyTick := result
			publishTick = &copyTick
		}
		mutated = true
		return nil
	})
	if err != nil {
		return entities.Tick{}, false, err
	}
	if mutated && publishTick != nil && uc.publisher != nil {
		uc.publisher.Publish(*publishTick)
	}
	return result, created, nil
}

// Get retrieves an owned Progress Tick and its children.
func (uc *ProgressUseCases) Get(ctx context.Context, key, externalID string) (entities.Tick, error) {
	var tick entities.Tick
	err := withTickerRead(ctx, uc.txRunner, key, entities.TickProgress, func(r ports.ReadTx, ticker entities.Ticker) error {
		var findErr error
		tick, _, findErr = r.Progress().FindByExternalID(ctx, ticker.ID, externalID)
		return findErr
	})
	return tick, err
}

// Acknowledge marks a failed root Progress Tick as acknowledged.
func (uc *ProgressUseCases) Acknowledge(ctx context.Context, id string) (entities.Tick, error) {
	var (
		tick    entities.Tick
		mutated bool
	)
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		loaded, _, err := tx.Progress().FindByID(ctx, id, true)
		if err != nil {
			return err
		}
		if loaded.Progress == nil || loaded.Progress.ParentID != nil {
			return entities.ErrNotFound
		}
		hidden, err := tx.Feed().HistoryHidden(ctx, id)
		if err != nil {
			return err
		}
		if hidden {
			return entities.ErrNotFound
		}
		changed, err := acknowledgeProgress(loaded.Progress)
		if err != nil {
			return err
		}
		if !changed {
			tick = loaded
			return nil
		}
		now := uc.clock()
		if err := tx.Progress().Acknowledge(ctx, id, now); err != nil {
			return err
		}
		loaded, err = tx.Progress().RecordEvent(ctx, loaded, now)
		if err != nil {
			return err
		}
		tick = loaded
		mutated = true
		return nil
	})
	if err != nil {
		return entities.Tick{}, err
	}
	if mutated && uc.publisher != nil {
		uc.publisher.Publish(tick)
	}
	return tick, nil
}

// ExpireStale fails ongoing Progress Ticks whose inactivity timeout has elapsed.
func (uc *ProgressUseCases) ExpireStale(ctx context.Context) ([]entities.Tick, error) {
	return uc.expire(ctx, func(tx ports.WriteTx) ([]string, error) {
		return tx.Progress().ListOngoingIDs(ctx)
	})
}

// Expire is ExpireStale for the named Progress Ticks only. Each is checked again,
// so one updated since it was found due stays ongoing.
func (uc *ProgressUseCases) Expire(ctx context.Context, ids []string) ([]entities.Tick, error) {
	return uc.expire(ctx, func(ports.WriteTx) ([]string, error) { return ids, nil })
}

func (uc *ProgressUseCases) expire(ctx context.Context, list func(ports.WriteTx) ([]string, error)) ([]entities.Tick, error) {
	now := uc.clock()
	var expired []entities.Tick
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		// The callback runs again if the database is busy.
		expired = nil
		ids, err := list(tx)
		if err != nil {
			return err
		}
		changedParents := make(map[string]bool)
		for _, id := range ids {
			t, hash, err := tx.Progress().FindByID(ctx, id, true)
			if err != nil {
				return err
			}
			p := t.Progress
			if p.ParentID != nil {
				parent, _, err := tx.Progress().FindByID(ctx, *p.ParentID, false)
				if err != nil {
					return err
				}
				if parent.Progress.Status != entities.ProgressOngoing {
					continue
				}
			}
			// An unreadable time must not keep the others from expiring; the
			// scheduler reports it.
			stale, err := ExpireProgress(p, now)
			if err != nil || !stale {
				continue
			}
			t, err = tx.Progress().Update(ctx, t, hash, now)
			if err != nil {
				return err
			}
			if p.ParentID == nil {
				expired = append(expired, t)
			} else {
				changedParents[*p.ParentID] = true
			}
		}
		for parentID := range changedParents {
			parent, _, err := tx.Progress().FindByID(ctx, parentID, true)
			if err != nil {
				return err
			}
			parent, err = tx.Progress().RecordEvent(ctx, parent, now)
			if err != nil {
				return err
			}
			expired = append(expired, parent)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if uc.publisher != nil {
		for _, tick := range expired {
			uc.publisher.Publish(tick)
		}
	}
	return expired, nil
}

func strPtr(v string) *string { return &v }

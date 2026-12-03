package usecases_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

func TestValidateContentAndTickerInput(t *testing.T) {
	c := entities.Content{Title: "  Backup finished  ", Topics: []string{"backup", "Backup", " Ops "}}
	if err := usecases.ValidateContent(&c); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if c.Title != "Backup finished" || c.Priority != "normal" || len(c.Topics) != 2 || c.Topics[0] != "backup" || c.Topics[1] != "Ops" {
		t.Fatalf("unexpected normalized content: %+v", c)
	}
	if _, _, err := usecases.ValidateTopicInput("bad/topic", ""); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected slash topic rejection, got %v", err)
	}
	if _, _, err := usecases.ValidateTopicInput("..", ""); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected dot-dot topic rejection, got %v", err)
	}
	if _, err := usecases.NormalizeTopicFilterValues([]string{"   "}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected blank topic filter rejection, got %v", err)
	}
	if err := usecases.ValidateContent(&entities.Content{Title: "Ok", Priority: "low"}); !errors.Is(err, entities.ErrInvalidInput) || err.Error() != "priority must be normal, high, or urgent" {
		t.Fatalf("expected unprefixed ErrInvalidInput, got %v", err)
	}
	if err := usecases.ValidateContent(&entities.Content{Title: strings.Repeat("界", 201)}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected title rune limit error, got %v", err)
	}
	if err := usecases.ValidateContent(&entities.Content{Title: "Ok", ImageURL: "https://user:pass@example.com/a.png"}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected credential URL rejection, got %v", err)
	}

	name, desc, allowed, err := usecases.ValidateTickerInput("  Build  ", "  CI  ", nil)
	if err != nil || name != "Build" || desc != "CI" || len(allowed) != 3 {
		t.Fatalf("unexpected ticker validation: %q %q %v err=%v", name, desc, allowed, err)
	}
	if _, _, _, err := usecases.ValidateTickerInput("Build", "", []entities.TickType{}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected empty allowed_types rejection, got %v", err)
	}
}

func TestDecisionRulesAndLateResolution(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	fallback := "reject"
	decision := entities.DecisionDetails{
		Status: "awaiting_decision", DeadlineAt: now.Format(time.RFC3339Nano),
		DefaultOption: &fallback, Options: []entities.DecisionOption{{ID: "approve"}, {ID: "reject"}},
	}
	resolution, err := usecases.ResolveDecision(&decision, "chosen", "approve", "operator", "human_choice", now)
	if err != nil || !resolution.Late || resolution.Status != "timed_out" || resolution.SelectedOption == nil ||
		*resolution.SelectedOption != fallback || resolution.Actor != "system" || resolution.Reason != "deadline_reached" {
		t.Fatalf("late resolution got %+v, err=%v", resolution, err)
	}
	usecases.ApplyDecisionResolution(&decision, resolution)
	if decision.Status != "timed_out" || len(decision.Audit) != 1 {
		t.Fatalf("applying resolution got state %+v", decision)
	}
	if _, err := usecases.ResolveDecision(&decision, "chosen", "approve", "operator", "human_choice", now); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("terminal decision accepted a second resolution: %v", err)
	}
}

func TestProgressRulesAndFeedQueryRules(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	firstAllocation, secondAllocation := 25.0, 75.0
	tick := entities.Tick{Progress: &entities.ProgressDetails{
		ProgressType: "percentage", Status: "ongoing", Sequence: 1,
		LastActivityAt: now.Format(time.RFC3339Nano), InactivityTimeoutSeconds: 15,
		Children: []entities.Tick{
			{Progress: &entities.ProgressDetails{Allocation: &firstAllocation, Percentage: 100}},
			{Progress: &entities.ProgressDetails{Allocation: &secondAllocation, Percentage: 50}},
		},
	}}
	if err := usecases.AggregateProgress(&tick); err != nil || tick.Progress.Percentage != 62.5 {
		t.Fatalf("got percentage=%v and err=%v", tick.Progress.Percentage, err)
	}
	expired, err := usecases.ExpireProgress(tick.Progress, now.Add(15*time.Second))
	if err != nil || !expired || tick.Progress.Status != "failed" {
		t.Fatalf("expiry got expired=%t status=%q err=%v", expired, tick.Progress.Status, err)
	}

	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	q, err := usecases.BuildFeedQuery(entities.FeedParams{
		Limit: 20, From: "2026-11-26", To: "2026-11-26", Topics: []string{"B", "a", "A"}, Types: []entities.TickType{entities.TickNotification},
	}, loc)
	if err != nil || q.Limit != 20 || len(q.Filters.Topics) != 2 || q.Filters.Topics[0] != "a" || q.Filters.Topics[1] != "b" || len(q.Filters.Dates) == 0 {
		t.Fatalf("unexpected query: %+v err=%v", q, err)
	}
	cursor, err := usecases.EncodeFeedCursor(q.FilterKey, entities.FeedPosition{Created: "2026-11-26T12:00:00.000000000Z", ID: "tick-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := usecases.BuildFeedQuery(entities.FeedParams{Cursor: cursor, Types: []entities.TickType{entities.TickProgress}}, loc); !errors.Is(err, entities.ErrFeedCursorFilter) {
		t.Fatalf("expected ErrFeedCursorFilter, got %v", err)
	}
}

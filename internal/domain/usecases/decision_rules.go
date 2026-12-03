package usecases

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// ValidateDecisionInput validates and constructs a new awaiting Decision Tick.
func ValidateDecisionInput(r entities.DecisionInput, await bool, now time.Time) (entities.Tick, error) {
	t := entities.Tick{Type: entities.TickDecision, Title: r.Title, Message: r.Message, ImageURL: r.ImageURL, Priority: r.Priority, Topics: r.Topics, URL: r.URL}
	if e := validateCommon(&t); e != nil {
		return t, e
	}
	if strings.TrimSpace(r.RequestID) == "" || utf8.RuneCountInString(r.RequestID) > 128 {
		return t, entities.InvalidInput("request_id must be 1 to 128 characters")
	}
	if len(r.Options) < 2 || len(r.Options) > 10 {
		return t, entities.InvalidInput("2 to 10 options are required")
	}
	seen := map[string]bool{}
	for _, o := range r.Options {
		if strings.TrimSpace(o.ID) == "" || utf8.RuneCountInString(o.ID) > 64 || strings.TrimSpace(o.Label) == "" || utf8.RuneCountInString(o.Label) > 120 || seen[o.ID] {
			return t, entities.InvalidInput("options require unique nonempty IDs and labels")
		}
		seen[o.ID] = true
	}
	if r.DefaultOption != nil && !seen[*r.DefaultOption] {
		return t, entities.InvalidInput("default_option must identify an option")
	}
	var deadline time.Time
	if await {
		if r.TimeoutSeconds == nil || *r.TimeoutSeconds < 1 || *r.TimeoutSeconds > 86400 || r.DeadlineAt != nil {
			return t, entities.InvalidInput("await requires timeout_seconds (1 to 86400) and no deadline_at")
		}
		deadline = now.Add(time.Duration(*r.TimeoutSeconds) * time.Second)
	} else {
		if r.DeadlineAt == nil || r.TimeoutSeconds != nil {
			return t, entities.InvalidInput("non-await requires deadline_at and no timeout_seconds")
		}
		var e error
		deadline, e = time.Parse(time.RFC3339Nano, *r.DeadlineAt)
		if e != nil {
			return t, entities.InvalidInput("deadline_at must be an RFC3339 UTC timestamp")
		}
		_, offset := deadline.Zone()
		if offset != 0 {
			return t, entities.InvalidInput("deadline_at must be UTC")
		}
	}
	t.Decision = &entities.DecisionDetails{
		RequestID:      r.RequestID,
		Await:          await,
		TimeoutSeconds: r.TimeoutSeconds,
		DeadlineAt:     stamp(deadline),
		Options:        r.Options,
		DefaultOption:  r.DefaultOption,
		Status:         entities.DecisionAwaiting,
		Audit:          []entities.DecisionAuditEvent{},
	}
	return t, nil
}

// DecisionDeadlineReached includes the deadline instant itself.
func DecisionDeadlineReached(deadlineAt string, now time.Time) (bool, error) {
	deadline, err := time.Parse(time.RFC3339Nano, deadlineAt)
	if err != nil {
		return false, err
	}
	return !now.Before(deadline), nil
}

// ValidateNewDecisionDeadline runs after checking for an existing request.
func ValidateNewDecisionDeadline(decision *entities.DecisionDetails, now time.Time) error {
	if decision.Await {
		return nil
	}
	reached, err := DecisionDeadlineReached(decision.DeadlineAt, now)
	if err != nil {
		return err
	}
	if reached {
		return entities.InvalidInput("deadline_at must be in the future")
	}
	return nil
}

// ResolveDecision calculates a terminal transition from the current Decision.
func ResolveDecision(decision *entities.DecisionDetails, status entities.DecisionStatus, option, actor, reason string, now time.Time) (entities.DecisionResolution, error) {
	if !decision.IsAwaiting() {
		return entities.DecisionResolution{}, entities.ErrConflict
	}
	reached, err := DecisionDeadlineReached(decision.DeadlineAt, now)
	if err != nil {
		return entities.DecisionResolution{}, err
	}
	late := status != entities.DecisionTimedOut && reached
	if late {
		status = entities.DecisionTimedOut
	}
	var selected *string
	switch status {
	case entities.DecisionChosen:
		if !decision.HasOption(option) {
			return entities.DecisionResolution{}, entities.InvalidInput("option_id must identify a Decision option")
		}
		selected = ptr(option)
	case entities.DecisionTimedOut:
		if !reached {
			return entities.DecisionResolution{}, entities.ErrConflict
		}
		selected = decision.DefaultOption
		actor = "system"
		reason = "deadline_reached"
	case entities.DecisionCancelled:
		if reason == "client_disconnected" {
			selected = decision.DefaultOption
		}
	default:
		return entities.DecisionResolution{}, entities.InvalidInput("invalid decision resolution")
	}
	return entities.DecisionResolution{Status: status, Actor: actor, Reason: reason, At: stamp(now), SelectedOption: selected, Late: late}, nil
}

// ApplyDecisionResolution mutates decision with the computed terminal resolution.
func ApplyDecisionResolution(decision *entities.DecisionDetails, r entities.DecisionResolution) {
	decision.Status = r.Status
	decision.SelectedOption = r.SelectedOption
	decision.ResolvedBy = ptr(r.Actor)
	decision.ResolutionReason = ptr(r.Reason)
	decision.ResolvedAt = ptr(r.At)
	decision.Audit = append(decision.Audit, entities.DecisionAuditEvent{
		Event: string(r.Status), Actor: r.Actor, OptionID: r.SelectedOption, At: r.At,
	})
}

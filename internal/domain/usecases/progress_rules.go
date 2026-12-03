package usecases

import (
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

const (
	maxRawValue       int64 = 9007199254740991
	maxTimeoutSeconds int64 = 86400 * 365
)

var progressIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}(\.[A-Za-z0-9_-]{1,64})?$`)

// ValidProgressID reports whether id is a valid root or root.child identifier.
func ValidProgressID(id string) bool { return progressIDPattern.MatchString(id) }

func validateProgressUpdate(externalID string, input entities.ProgressInput) error {
	if !ValidProgressID(externalID) {
		return entities.InvalidInput("external_id must be a root or root.child identifier")
	}
	if input.Sequence <= 0 {
		return entities.InvalidInput("sequence must be positive")
	}
	if strings.Contains(externalID, ".") && input.Topics != nil && len(*input.Topics) > 0 {
		return entities.InvalidInput("child progress Ticks cannot set topics")
	}
	return nil
}

func newProgressTick(ticker entities.Ticker, externalID string, r entities.ProgressInput, parent *entities.Tick, now time.Time) (entities.Tick, error) {
	p := &entities.ProgressDetails{
		ExternalID:               externalID,
		ProgressType:             r.ProgressType,
		Status:                   entities.ProgressOngoing,
		Sequence:                 r.Sequence,
		InactivityTimeoutSeconds: 600,
		LastActivityAt:           stamp(now),
	}
	t := entities.Tick{TickerID: ticker.ID, TickerName: ticker.Name, Type: entities.TickProgress, Progress: p}
	if parent != nil {
		p.ParentID = ptr(parent.ID)
		p.ProgressType = parent.Progress.ProgressType
		if len(r.Children) > 0 {
			return t, entities.InvalidInput("children cannot have children")
		}
	}
	if p.ProgressType == entities.ProgressRaw {
		p.RawTotal = r.RawTotal
		p.RawCurrent = ptr(int64(0))
		if p.RawTotal == nil {
			return t, entities.InvalidInput("raw_total is required at creation")
		}
	}
	if p.ProgressType == entities.ProgressPercentage && parent != nil {
		p.Allocation = r.Allocation
		if p.Allocation == nil || math.IsNaN(*p.Allocation) || math.IsInf(*p.Allocation, 0) || *p.Allocation <= 0 || *p.Allocation > 100 {
			return t, entities.InvalidInput("child allocation must be greater than zero and at most 100")
		}
	}
	if e := applyProgressValues(&t, r, true); e != nil {
		return t, e
	}
	return t, nil
}

func applyProgressValues(t *entities.Tick, r entities.ProgressInput, creating bool) error {
	p := t.Progress
	if r.Title != nil {
		t.Title = *r.Title
	}
	if r.Message != nil {
		t.Message = *r.Message
	}
	if r.ImageURL != nil {
		t.ImageURL = *r.ImageURL
	}
	if r.Priority != nil {
		t.Priority = *r.Priority
	}
	if r.URL != nil {
		t.URL = *r.URL
	}
	if creating {
		if r.Topics != nil {
			t.Topics = *r.Topics
		}
		if e := validateCommon(t); e != nil {
			return e
		}
	} else {
		if p.ParentID == nil && r.Topics != nil {
			normalized, err := NormalizeTopicNames(*r.Topics)
			if err != nil {
				return err
			}
			if !topicSetsEqual(t.Topics, normalized) {
				return entities.Conflict("topics are immutable")
			}
		}
		if e := validateSharedFields(t); e != nil {
			return e
		}
	}
	if r.ProgressType != "" && r.ProgressType != p.ProgressType {
		return entities.Conflict("progress_type is immutable")
	}
	if r.Status != "" && r.Status != entities.ProgressOngoing && r.Status != entities.ProgressCompleted && r.Status != entities.ProgressFailed {
		return entities.InvalidInput("status must be ongoing, completed, or failed")
	}
	if creating && r.Status != "" && r.Status != entities.ProgressOngoing {
		return entities.InvalidInput("new progress Ticks must start ongoing")
	}
	if r.InactivityTimeoutSeconds != nil {
		if *r.InactivityTimeoutSeconds < 0 || *r.InactivityTimeoutSeconds > maxTimeoutSeconds {
			return entities.InvalidInput("invalid inactivity_timeout_seconds")
		}
		p.InactivityTimeoutSeconds = *r.InactivityTimeoutSeconds
	}
	if p.ProgressType == entities.ProgressRaw {
		if r.Percentage != nil || r.Allocation != nil {
			return entities.InvalidInput("raw progress accepts raw_current, not percentage or allocation")
		}
		if p.RawTotal == nil || *p.RawTotal <= 0 || *p.RawTotal > maxRawValue {
			return entities.InvalidInput("raw_total must be a positive safe integer")
		}
		if r.RawTotal != nil && *r.RawTotal != *p.RawTotal {
			return entities.Conflict("raw_total is immutable")
		}
		if r.RawCurrent != nil {
			if *r.RawCurrent < 0 || *r.RawCurrent > *p.RawTotal {
				return entities.InvalidInput("raw_current must be between zero and raw_total")
			}
			p.RawCurrent = ptr(*r.RawCurrent)
		}
		p.Percentage = float64(*p.RawCurrent) / float64(*p.RawTotal) * 100
	} else if p.ProgressType == entities.ProgressPercentage {
		if r.RawCurrent != nil || r.RawTotal != nil {
			return entities.InvalidInput("percentage progress accepts percentage, not raw fields")
		}
		if r.Allocation != nil && (p.Allocation == nil || *r.Allocation != *p.Allocation) {
			return entities.Conflict("allocation is immutable and only valid for children")
		}
		if r.Percentage != nil {
			if math.IsNaN(*r.Percentage) || math.IsInf(*r.Percentage, 0) || *r.Percentage < 0 || *r.Percentage > 100 {
				return entities.InvalidInput("percentage must be between zero and 100")
			}
			p.Percentage = *r.Percentage
		}
	} else {
		return entities.InvalidInput("progress_type must be raw or percentage")
	}
	if r.Status != "" {
		p.Status = r.Status
	}
	if p.Status == entities.ProgressCompleted && len(p.Children) == 0 {
		p.Percentage = 100
		if p.RawTotal != nil {
			p.RawCurrent = ptr(*p.RawTotal)
		}
	}
	return nil
}

// AggregateProgress recomputes parent progress and validates completion invariants from children.
func AggregateProgress(parent *entities.Tick) error {
	p := parent.Progress
	var allocation, percent float64
	var rawAllocated, rawCurrent int64
	for _, child := range p.Children {
		c := child.Progress
		if p.ProgressType == entities.ProgressRaw {
			if *c.RawTotal > *p.RawTotal-rawAllocated {
				return entities.InvalidInput("child raw totals exceed the parent raw_total")
			}
			rawAllocated += *c.RawTotal
			rawCurrent += *c.RawCurrent
		} else {
			allocation += *c.Allocation
			percent += *c.Allocation * c.Percentage / 100
		}
	}
	if p.ProgressType == entities.ProgressRaw {
		p.RawCurrent = ptr(rawCurrent)
		p.Percentage = float64(rawCurrent) / float64(*p.RawTotal) * 100
	} else {
		if allocation > 100+1e-9 {
			return entities.InvalidInput("child allocations exceed 100")
		}
		p.Percentage = math.Min(100, percent)
	}
	if p.Status == entities.ProgressCompleted {
		if p.ProgressType == entities.ProgressRaw && rawAllocated != *p.RawTotal || p.ProgressType == entities.ProgressPercentage && math.Abs(allocation-100) > 1e-9 {
			return entities.Conflict("full parent total must be allocated before completion")
		}
		for _, child := range p.Children {
			if child.Progress.Status != entities.ProgressCompleted {
				return entities.Conflict("all children must be completed first")
			}
		}
	}
	return nil
}

// CheckProgressRevision recognizes an idempotent replay of the latest request.
func CheckProgressRevision(current *entities.ProgressDetails, request entities.ProgressInput, sameRequest bool) (bool, error) {
	if request.Sequence == current.Sequence && sameRequest {
		return true, nil
	}
	if request.Sequence <= current.Sequence || current.IsTerminal() {
		return false, entities.ErrConflict
	}
	if len(request.Children) > 0 {
		return false, entities.Conflict("declare bundled children only at root creation")
	}
	return false, nil
}

func checkProgressParent(parent *entities.ProgressDetails, creating bool) error {
	if parent.IsTerminal() {
		return entities.ErrConflict
	}
	if creating && len(parent.Children) == 0 && parent.Percentage != 0 {
		return entities.Conflict("first child requires zero direct parent progress")
	}
	if creating && len(parent.Children) >= 50 {
		return entities.InvalidInput("at most 50 children are allowed")
	}
	return nil
}

func checkProgressBundle(parent *entities.ProgressDetails, childCount int) error {
	if childCount > 50 || parent.Percentage != 0 {
		return entities.InvalidInput("bundled children require zero direct progress and at most 50 children")
	}
	return nil
}

func checkBundledChildID(id string, seen map[string]bool) error {
	if !ValidProgressID(id) || strings.Contains(id, ".") || seen[id] {
		return entities.InvalidInput("child IDs must be unique single-level identifiers")
	}
	return nil
}

func applyProgressUpdate(tick *entities.Tick, request entities.ProgressInput, now time.Time) error {
	if len(tick.Progress.Children) > 0 && (request.RawCurrent != nil || request.Percentage != nil) {
		return entities.Conflict("parent progress is derived from its children")
	}
	if err := applyProgressValues(tick, request, false); err != nil {
		return err
	}
	if len(tick.Progress.Children) > 0 {
		if err := AggregateProgress(tick); err != nil {
			return err
		}
	}
	tick.Progress.Sequence = request.Sequence
	tick.Progress.LastActivityAt = stamp(now)
	return nil
}

func acknowledgeProgress(progress *entities.ProgressDetails) (bool, error) {
	if progress.Status != entities.ProgressFailed {
		return false, entities.ErrConflict
	}
	if progress.Acknowledged {
		return false, nil
	}
	progress.Acknowledged = true
	return true, nil
}

// ExpireProgress transitions an ongoing Progress Tick to failed if its inactivity timeout elapsed.
func ExpireProgress(progress *entities.ProgressDetails, now time.Time) (bool, error) {
	if progress.IsTerminal() {
		return false, nil
	}
	last, err := time.Parse(time.RFC3339Nano, progress.LastActivityAt)
	if err != nil {
		return false, err
	}
	if progress.InactivityTimeoutSeconds == 0 || now.Before(last.Add(time.Duration(progress.InactivityTimeoutSeconds)*time.Second)) {
		return false, nil
	}
	progress.Status = entities.ProgressFailed
	return true, nil
}

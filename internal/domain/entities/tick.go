package entities

import "slices"

// TickType identifies the kind of Tick.
type TickType string

const (
	TickNotification TickType = "notification"
	TickProgress     TickType = "progress"
	TickDecision     TickType = "decision"
)

// Priority identifies the urgency level of a Tick.
type Priority string

const (
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"
)

// ProgressType identifies how progress is measured.
type ProgressType string

const (
	ProgressRaw        ProgressType = "raw"
	ProgressPercentage ProgressType = "percentage"
)

// ProgressStatus identifies the lifecycle state of a Progress Tick.
type ProgressStatus string

const (
	ProgressOngoing   ProgressStatus = "ongoing"
	ProgressCompleted ProgressStatus = "completed"
	ProgressFailed    ProgressStatus = "failed"
)

// DecisionStatus identifies the lifecycle state of a Decision Tick.
type DecisionStatus string

const (
	DecisionAwaiting  DecisionStatus = "awaiting_decision"
	DecisionChosen    DecisionStatus = "chosen"
	DecisionTimedOut  DecisionStatus = "timed_out"
	DecisionCancelled DecisionStatus = "cancelled"
)

// Tick is the core domain entity representing a Notification, Progress, or Decision event.
type Tick struct {
	ID            string
	EventSequence int64
	TickerID      string
	TickerName    string
	Type          TickType
	Title         string
	Message       string
	ImageURL      string
	Priority      Priority
	Topics        []string
	URL           string
	CreatedAt     string
	UpdatedAt     string
	Progress      *ProgressDetails
	Decision      *DecisionDetails
}

// ProgressDetails holds the state of a root or child Progress Tick.
type ProgressDetails struct {
	ExternalID               string
	ParentID                 *string
	ProgressType             ProgressType
	RawTotal                 *int64
	RawCurrent               *int64
	Percentage               float64
	Allocation               *float64
	Status                   ProgressStatus
	Sequence                 int64
	InactivityTimeoutSeconds int64
	LastActivityAt           string
	Acknowledged             bool
	Children                 []Tick
}

// IsTerminal reports whether the Progress Tick has reached a terminal state.
func (p ProgressDetails) IsTerminal() bool {
	return p.Status != ProgressOngoing
}

// DecisionOption represents a selectable choice in a Decision Tick.
type DecisionOption struct {
	ID    string
	Label string
}

// DecisionAuditEvent records an immutable lifecycle event for a Decision.
type DecisionAuditEvent struct {
	Event    string
	Actor    string
	OptionID *string
	At       string
}

// DecisionDetails holds the state and audit trail of a Decision Tick.
type DecisionDetails struct {
	RequestID        string
	Await            bool
	TimeoutSeconds   *int64
	DeadlineAt       string
	Options          []DecisionOption
	DefaultOption    *string
	Status           DecisionStatus
	SelectedOption   *string
	ResolvedBy       *string
	ResolutionReason *string
	ResolvedAt       *string
	Audit            []DecisionAuditEvent
}

// IsAwaiting reports whether the Decision is still waiting for resolution.
func (d DecisionDetails) IsAwaiting() bool {
	return d.Status == DecisionAwaiting
}

// HasOption reports whether id matches one of the Decision's options.
func (d DecisionDetails) HasOption(id string) bool {
	return slices.ContainsFunc(d.Options, func(candidate DecisionOption) bool {
		return candidate.ID == id
	})
}

// Content contains the editable fields shared by Tick types.
type Content struct {
	Title    string
	Message  string
	ImageURL string
	Priority Priority
	Topics   []string
	URL      string
}

// Content extracts the shared Content fields from a Tick.
func (t Tick) Content() Content {
	return Content{
		Title: t.Title, Message: t.Message, ImageURL: t.ImageURL,
		Priority: t.Priority, Topics: t.Topics, URL: t.URL,
	}
}

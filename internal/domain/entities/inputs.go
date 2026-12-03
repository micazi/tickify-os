package entities

// ProgressInput describes a request to create or update a Progress Tick.
type ProgressInput struct {
	Title                    *string
	Message                  *string
	ImageURL                 *string
	Priority                 *Priority
	Topics                   *[]string
	URL                      *string
	Sequence                 int64
	ProgressType             ProgressType
	RawTotal                 *int64
	RawCurrent               *int64
	Percentage               *float64
	Allocation               *float64
	Status                   ProgressStatus
	InactivityTimeoutSeconds *int64
	Children                 []ProgressChildInput
}

// ProgressChildInput defines a child Progress Tick bundled at root creation.
type ProgressChildInput struct {
	ID         string
	Title      string
	Message    string
	ImageURL   string
	Priority   Priority
	RawTotal   *int64
	Allocation *float64
}

// DecisionInput describes a request to create a Decision Tick.
type DecisionInput struct {
	RequestID      string
	Title          string
	Message        string
	ImageURL       string
	Priority       Priority
	Topics         []string
	URL            string
	Options        []DecisionOption
	DefaultOption  *string
	TimeoutSeconds *int64
	DeadlineAt     *string
}

// DecisionResolution holds the computed terminal state transition for a Decision.
type DecisionResolution struct {
	Status         DecisionStatus
	Actor          string
	Reason         string
	At             string
	SelectedOption *string
	Late           bool
}

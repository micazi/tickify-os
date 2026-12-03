package sqlite

type tickerRow struct {
	ID               string
	Name             string
	Description      string
	KeyPrefix        string
	CreatedAt        string
	RevokedAt        string
	AllowedTypes     []string
	TopicsRestricted bool
	AllowedTopics    []string
}

type tickRow struct {
	ID            string
	TickerID      string
	TickerName    string
	EventSequence int64
	Type          string
	Title         string
	Message       string
	ImageURL      string
	Priority      string
	TopicsJSON    string
	URL           string
	CreatedAt     string
	UpdatedAt     string
}

type progressRow struct {
	TickID                   string
	TickerID                 string
	ExternalID               string
	ParentTickID             *string
	ProgressType             string
	RawTotal                 *int64
	RawCurrent               *int64
	Percentage               float64
	Allocation               *float64
	Status                   string
	ClientSequence           int64
	RequestHash              string
	InactivityTimeoutSeconds int64
	LastActivityAt           string
	Acknowledged             bool
}

type decisionRow struct {
	TickID           string
	TickerID         string
	RequestID        string
	RequestHash      string
	AwaitMode        bool
	TimeoutSeconds   *int64
	DeadlineAt       string
	DefaultOption    *string
	Status           string
	SelectedOption   *string
	ResolvedBy       *string
	ResolutionReason *string
	ResolvedAt       *string
}

type decisionOptionRow struct {
	DecisionID string
	OptionID   string
	Label      string
	Position   int
}

type decisionAuditRow struct {
	DecisionID string
	Event      string
	Actor      string
	OptionID   *string
	At         string
}

type hydratedTickRow struct {
	Tick     tickRow
	Progress *progressRow
	Children []hydratedTickRow
	Decision *decisionRow
	Options  []decisionOptionRow
	Audit    []decisionAuditRow
}

type awaitingDecisionRow struct {
	TickID     string
	DeadlineAt string
}

type feedDateRangeRow struct {
	From  string
	Until string
}

type feedFilterRow struct {
	Dates   []feedDateRangeRow
	Topics  []string
	Tickers []string
	Types   []string
}

type feedPositionRow struct {
	ID      string
	Created string
}

type feedQueryRow struct {
	Limit      int
	Cursor     *feedPositionRow
	Filters    feedFilterRow
	ActiveOnly bool
	TimeZone   string
}

type feedPageRow struct {
	EventSequence int64
	Items         []hydratedTickRow
	Active        []hydratedTickRow
	Decisions     []hydratedTickRow
	NextPosition  *feedPositionRow
	TimeZone      string
	FailedCutoff  string
}

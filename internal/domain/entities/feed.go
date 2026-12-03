package entities

const FeedTimeLayout = "2006-01-02T15:04:05.000000000Z"

// FeedDateRange defines a UTC half-open interval [From, Until).
type FeedDateRange struct {
	From  string
	Until string
}

// FeedFilters holds normalized feed filtering criteria.
type FeedFilters struct {
	// nil means any date. An empty non-nil slice represents a skipped day.
	Dates   []FeedDateRange
	Topics  []string
	Tickers []string
	Types   []TickType
}

// FeedPosition identifies a pagination cursor position.
type FeedPosition struct {
	Created string
	ID      string
}

// FeedParams holds decoded, typed feed query parameters.
type FeedParams struct {
	Limit      int
	Cursor     string
	From       string
	To         string
	Topics     []string
	Tickers    []string
	Types      []TickType
	ActiveOnly bool
}

// FeedQuery is a validated, ready-to-execute feed query.
type FeedQuery struct {
	Limit      int
	Cursor     *FeedPosition
	FilterKey  string
	Filters    FeedFilters
	ActiveOnly bool
	TimeZone   string
}

// FeedPage is a paginated feed snapshot returned by the repository.
type FeedPage struct {
	HistoryRevision int64
	FilterKey       string
	EventSequence   int64
	Items           []Tick
	Active          []Tick
	Decisions       []Tick
	NextCursor      string
	DateRanges      []FeedDateRange
	TimeZone        string
	FailedCutoff    string
}

// HistorySelection identifies either explicit root IDs or all matching History.
type HistorySelection struct {
	IDs []string
	All bool
	// ExcludeIDs removes root IDs from an All selection.
	ExcludeIDs []string
	Params     FeedParams
	FilterKey  string
}

// HistoryCandidates constrains a selection to the state observed at preview.
type HistoryCandidates struct {
	IDs          []string
	ExcludeIDs   []string
	Filters      FeedFilters
	Watermark    int64
	FailedCutoff string
}

type HistoryFingerprint struct {
	Count  int64
	Digest string
}

type HistoryPreview struct {
	Count        int64
	Confirmation string
}

type HistoryDeletion struct {
	Count    int64
	Revision int64
}

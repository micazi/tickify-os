package server

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// NotificationTickRequest is the public wire payload for POST /api/v1/notify.
type NotificationTickRequest struct {
	Title    string   `json:"title"`
	Message  string   `json:"message,omitempty"`
	Priority string   `json:"priority,omitempty"`
	ImageURL string   `json:"image_url,omitempty"`
	Topics   []string `json:"topics,omitempty"`
	URL      string   `json:"url,omitempty"`
}

// ProgressChildRequest is the public wire payload for bundled children on root creation.
type ProgressChildRequest struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Message    string   `json:"message,omitempty"`
	ImageURL   string   `json:"image_url,omitempty"`
	Priority   string   `json:"priority,omitempty"`
	RawTotal   *int64   `json:"raw_total,omitempty"`
	Allocation *float64 `json:"allocation,omitempty"`
}

// ProgressTickRequest is the public wire payload for PUT /api/v1/progress/{external_id}.
type ProgressTickRequest struct {
	Title                    *string                `json:"title,omitempty"`
	Message                  *string                `json:"message,omitempty"`
	ImageURL                 *string                `json:"image_url,omitempty"`
	Priority                 *string                `json:"priority,omitempty"`
	Topics                   *[]string              `json:"topics,omitempty"`
	URL                      *string                `json:"url,omitempty"`
	Sequence                 int64                  `json:"sequence"`
	ProgressType             string                 `json:"progress_type,omitempty"`
	RawTotal                 *int64                 `json:"raw_total,omitempty"`
	RawCurrent               *int64                 `json:"raw_current,omitempty"`
	Percentage               *float64               `json:"percentage,omitempty"`
	Allocation               *float64               `json:"allocation,omitempty"`
	Status                   string                 `json:"status,omitempty"`
	InactivityTimeoutSeconds *int64                 `json:"inactivity_timeout_seconds,omitempty"`
	Children                 []ProgressChildRequest `json:"children,omitempty"`
}

// DecisionOption is shared between Decision requests and responses.
type DecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// DecisionTickRequest is the public wire payload for POST /api/v1/decide.
type DecisionTickRequest struct {
	RequestID      string           `json:"request_id"`
	Title          string           `json:"title"`
	Message        string           `json:"message,omitempty"`
	ImageURL       string           `json:"image_url,omitempty"`
	Priority       string           `json:"priority,omitempty"`
	Topics         []string         `json:"topics,omitempty"`
	URL            string           `json:"url,omitempty"`
	Options        []DecisionOption `json:"options"`
	DefaultOption  *string          `json:"default_option,omitempty"`
	TimeoutSeconds *int64           `json:"timeout_seconds,omitempty"`
	DeadlineAt     *string          `json:"deadline_at,omitempty"`
}

// TickResponse is the shared wire response envelope for Notification, Progress, and Decision Ticks.
type TickResponse struct {
	ID            string                   `json:"id"`
	EventSequence int64                    `json:"event_sequence"`
	TickerID      string                   `json:"ticker_id"`
	TickerName    string                   `json:"ticker_name"`
	Type          string                   `json:"type" enum:"notification,decision,progress"`
	Title         string                   `json:"title"`
	Message       string                   `json:"message,omitempty"`
	ImageURL      string                   `json:"image_url,omitempty"`
	Priority      string                   `json:"priority" enum:"normal,high,urgent"`
	Topics        []string                 `json:"topics,omitempty"`
	URL           string                   `json:"url,omitempty"`
	CreatedAt     string                   `json:"created_at"`
	UpdatedAt     string                   `json:"updated_at"`
	Progress      *ProgressDetailsResponse `json:"progress,omitempty"`
	Decision      *DecisionDetailsResponse `json:"decision,omitempty"`
}

// ProgressDetailsResponse is the wire payload for Progress details.
type ProgressDetailsResponse struct {
	ExternalID               string         `json:"external_id"`
	ParentID                 *string        `json:"parent_id,omitempty"`
	ProgressType             string         `json:"progress_type" enum:"raw,percentage"`
	RawTotal                 *int64         `json:"raw_total,omitempty"`
	RawCurrent               *int64         `json:"raw_current,omitempty"`
	Percentage               float64        `json:"percentage"`
	Allocation               *float64       `json:"allocation,omitempty"`
	Status                   string         `json:"status" enum:"ongoing,completed,failed"`
	Sequence                 int64          `json:"sequence"`
	InactivityTimeoutSeconds int64          `json:"inactivity_timeout_seconds"`
	LastActivityAt           string         `json:"last_activity_at"`
	Acknowledged             bool           `json:"acknowledged"`
	Children                 []TickResponse `json:"children,omitempty"`
}

// DecisionAuditEventResponse is the wire payload for one Decision audit event.
type DecisionAuditEventResponse struct {
	Event    string  `json:"event"`
	Actor    string  `json:"actor"`
	OptionID *string `json:"option_id"`
	At       string  `json:"at"`
}

// DecisionDetailsResponse is the wire payload for Decision details.
type DecisionDetailsResponse struct {
	RequestID        string                       `json:"request_id"`
	Await            bool                         `json:"await"`
	TimeoutSeconds   *int64                       `json:"timeout_seconds,omitempty"`
	DeadlineAt       string                       `json:"deadline_at"`
	Options          []DecisionOption             `json:"options"`
	DefaultOption    *string                      `json:"default_option"`
	Status           string                       `json:"status" enum:"awaiting_decision,chosen,timed_out,cancelled"`
	SelectedOption   *string                      `json:"selected_option"`
	ResolvedBy       *string                      `json:"resolved_by"`
	ResolutionReason *string                      `json:"resolution_reason"`
	ResolvedAt       *string                      `json:"resolved_at"`
	Audit            []DecisionAuditEventResponse `json:"audit"`
}

// TopicResponse is the dashboard wire payload for a managed Topic.
type TopicResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
}

// TickerResponse is the dashboard wire payload for a Ticker.
type TickerResponse struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	KeyPrefix        string   `json:"key_prefix"`
	CreatedAt        string   `json:"created_at"`
	RevokedAt        string   `json:"revoked_at,omitempty"`
	AllowedTypes     []string `json:"allowed_types"`
	TopicsRestricted bool     `json:"topics_restricted"`
	AllowedTopics    []string `json:"allowed_topics"`
}

// CreatedTickerResponse is returned once when a Ticker is created.
type CreatedTickerResponse struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	KeyPrefix        string   `json:"key_prefix"`
	CreatedAt        string   `json:"created_at"`
	AllowedTypes     []string `json:"allowed_types"`
	TopicsRestricted bool     `json:"topics_restricted"`
	AllowedTopics    []string `json:"allowed_topics"`
	Key              string   `json:"key"`
}

// FeedDateRangeResponse represents one UTC filter boundary interval.
type FeedDateRangeResponse struct {
	From  string `json:"from,omitempty"`
	Until string `json:"until,omitempty"`
}

// FeedPageResponse is the dashboard wire payload for GET /api/v1/feed.
type FeedPageResponse struct {
	HistoryRevision int64                   `json:"history_revision"`
	FilterKey       string                  `json:"filter_key"`
	EventSequence   int64                   `json:"event_sequence"`
	Items           []TickResponse          `json:"items"`
	Active          []TickResponse          `json:"active"`
	Decisions       []TickResponse          `json:"decisions"`
	NextCursor      string                  `json:"next_cursor"`
	DateRanges      []FeedDateRangeResponse `json:"date_ranges"`
	TimeZone        string                  `json:"time_zone"`
	FailedCutoff    string                  `json:"failed_cutoff"`
}

// FeedRequestQuery captures query parameters for GET /api/v1/feed.
type FeedRequestQuery struct {
	Limit      string `query:"limit"`
	Cursor     string `query:"cursor"`
	From       string `query:"from"`
	To         string `query:"to"`
	Topics     string `query:"topics"`
	Tickers    string `query:"tickers"`
	Types      string `query:"types"`
	ActiveOnly bool   `query:"active_only"`
}

type accountResponse struct {
	Username               string `json:"username"`
	Language               string `json:"language"`
	ThemeMode              string `json:"theme_mode"`
	TimeZone               string `json:"time_zone"`
	TOTPEnabled            bool   `json:"totp_enabled"`
	RecoveryCodesRemaining int    `json:"recovery_codes_remaining"`
}

type sessionResponse struct {
	UserAgent string `json:"user_agent"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
	Current   bool   `json:"current"`
}

type deviceResponse struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Platform        string `json:"platform" enum:"ios,android,unknown"`
	PlatformVersion string `json:"platform_version"`
	AppVersion      string `json:"app_version"`
	TokenPrefix     string `json:"token_prefix"`
	CreatedAt       string `json:"created_at"`
	LastSeenAt      string `json:"last_seen_at"`
	// Encrypted is true when the device paired with an end-to-end encryption key.
	Encrypted bool `json:"encrypted"`
	// Push is the device's relay push readiness.
	Push string `json:"push" enum:"no_key,no_token,unsupported,ready"`
}

func deviceFromEntity(d entities.ConnectedDevice) deviceResponse {
	return deviceResponse{
		ID:              d.ID,
		Name:            d.Name,
		Platform:        string(d.Platform),
		PlatformVersion: d.PlatformVersion,
		AppVersion:      d.AppVersion,
		TokenPrefix:     d.TokenPrefix,
		CreatedAt:       d.CreatedAt,
		LastSeenAt:      d.LastSeenAt,
		Encrypted:       d.Encrypted(),
		Push:            string(d.PushState()),
	}
}

type appearanceResponse struct {
	LightPrimary string `json:"light_primary"`
	DarkPrimary  string `json:"dark_primary"`
	LightContent string `json:"light_content"`
	DarkContent  string `json:"dark_content"`
	LightLogo    bool   `json:"light_logo"`
	DarkLogo     bool   `json:"dark_logo"`
	Version      int64  `json:"version"`
	ServerTitle  string `json:"server_title,omitempty"`
}

func accountFromEntity(a entities.AccountSummary) accountResponse {
	return accountResponse{
		Username:               a.Username,
		Language:               a.Language,
		ThemeMode:              a.ThemeMode,
		TimeZone:               a.TimeZone,
		TOTPEnabled:            a.TOTPEnabled,
		RecoveryCodesRemaining: a.RecoveryCodesRemaining,
	}
}

func appearanceFromEntity(a entities.Appearance) appearanceResponse {
	return appearanceResponse{
		LightPrimary: a.LightPrimary,
		DarkPrimary:  a.DarkPrimary,
		LightContent: a.LightContent,
		DarkContent:  a.DarkContent,
		LightLogo:    a.LightLogo,
		DarkLogo:     a.DarkLogo,
		Version:      a.Version,
	}
}

func contentFromDTO(r NotificationTickRequest) entities.Content {
	return entities.Content{
		Title:    r.Title,
		Message:  r.Message,
		ImageURL: r.ImageURL,
		Priority: entities.Priority(r.Priority),
		Topics:   r.Topics,
		URL:      r.URL,
	}
}

func progressInputFromDTO(r ProgressTickRequest) entities.ProgressInput {
	var children []entities.ProgressChildInput
	if r.Children != nil {
		children = make([]entities.ProgressChildInput, len(r.Children))
		for i, c := range r.Children {
			children[i] = entities.ProgressChildInput{
				ID:         c.ID,
				Title:      c.Title,
				Message:    c.Message,
				ImageURL:   c.ImageURL,
				Priority:   entities.Priority(c.Priority),
				RawTotal:   c.RawTotal,
				Allocation: c.Allocation,
			}
		}
	}
	var priority *entities.Priority
	if r.Priority != nil {
		p := entities.Priority(*r.Priority)
		priority = &p
	}
	return entities.ProgressInput{
		Title:                    r.Title,
		Message:                  r.Message,
		ImageURL:                 r.ImageURL,
		Priority:                 priority,
		Topics:                   r.Topics,
		URL:                      r.URL,
		Sequence:                 r.Sequence,
		ProgressType:             entities.ProgressType(r.ProgressType),
		RawTotal:                 r.RawTotal,
		RawCurrent:               r.RawCurrent,
		Percentage:               r.Percentage,
		Allocation:               r.Allocation,
		Status:                   entities.ProgressStatus(r.Status),
		InactivityTimeoutSeconds: r.InactivityTimeoutSeconds,
		Children:                 children,
	}
}

func decisionInputFromDTO(r DecisionTickRequest) entities.DecisionInput {
	var opts []entities.DecisionOption
	if r.Options != nil {
		opts = make([]entities.DecisionOption, len(r.Options))
		for i, o := range r.Options {
			opts[i] = entities.DecisionOption{ID: o.ID, Label: o.Label}
		}
	}
	return entities.DecisionInput{
		RequestID:      r.RequestID,
		Title:          r.Title,
		Message:        r.Message,
		ImageURL:       r.ImageURL,
		Priority:       entities.Priority(r.Priority),
		Topics:         r.Topics,
		URL:            r.URL,
		Options:        opts,
		DefaultOption:  r.DefaultOption,
		TimeoutSeconds: r.TimeoutSeconds,
		DeadlineAt:     r.DeadlineAt,
	}
}

// TickFromEntity converts entities.Tick to TickResponse.
func TickFromEntity(t entities.Tick) TickResponse {
	out := TickResponse{
		ID:            t.ID,
		EventSequence: t.EventSequence,
		TickerID:      t.TickerID,
		TickerName:    t.TickerName,
		Type:          string(t.Type),
		Title:         t.Title,
		Message:       t.Message,
		ImageURL:      t.ImageURL,
		Priority:      string(t.Priority),
		Topics:        t.Topics,
		URL:           t.URL,
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
	}
	if t.Progress != nil {
		p := t.Progress
		var children []TickResponse
		if len(p.Children) > 0 {
			children = make([]TickResponse, len(p.Children))
			for i, c := range p.Children {
				children[i] = TickFromEntity(c)
			}
		}
		out.Progress = &ProgressDetailsResponse{
			ExternalID:               p.ExternalID,
			ParentID:                 p.ParentID,
			ProgressType:             string(p.ProgressType),
			RawTotal:                 p.RawTotal,
			RawCurrent:               p.RawCurrent,
			Percentage:               p.Percentage,
			Allocation:               p.Allocation,
			Status:                   string(p.Status),
			Sequence:                 p.Sequence,
			InactivityTimeoutSeconds: p.InactivityTimeoutSeconds,
			LastActivityAt:           p.LastActivityAt,
			Acknowledged:             p.Acknowledged,
			Children:                 children,
		}
	}
	if t.Decision != nil {
		d := t.Decision
		opts := make([]DecisionOption, len(d.Options))
		for i, o := range d.Options {
			opts[i] = DecisionOption{ID: o.ID, Label: o.Label}
		}
		audit := make([]DecisionAuditEventResponse, len(d.Audit))
		for i, a := range d.Audit {
			audit[i] = DecisionAuditEventResponse{
				Event:    a.Event,
				Actor:    a.Actor,
				OptionID: a.OptionID,
				At:       a.At,
			}
		}
		out.Decision = &DecisionDetailsResponse{
			RequestID:        d.RequestID,
			Await:            d.Await,
			TimeoutSeconds:   d.TimeoutSeconds,
			DeadlineAt:       d.DeadlineAt,
			Options:          opts,
			DefaultOption:    d.DefaultOption,
			Status:           string(d.Status),
			SelectedOption:   d.SelectedOption,
			ResolvedBy:       d.ResolvedBy,
			ResolutionReason: d.ResolutionReason,
			ResolvedAt:       d.ResolvedAt,
			Audit:            audit,
		}
	}
	return out
}

func topicFromEntity(t entities.Topic) TopicResponse {
	return TopicResponse{
		Name:        t.Name,
		Description: t.Description,
		CreatedAt:   t.CreatedAt,
	}
}

func tickerFromEntity(t entities.Ticker) TickerResponse {
	allowed := make([]string, len(t.AllowedTypes))
	for i, kind := range t.AllowedTypes {
		allowed[i] = string(kind)
	}
	allowedTopics := make([]string, len(t.AllowedTopics))
	copy(allowedTopics, t.AllowedTopics)
	return TickerResponse{
		ID:               t.ID,
		Name:             t.Name,
		Description:      t.Description,
		KeyPrefix:        t.KeyPrefix,
		CreatedAt:        t.CreatedAt,
		RevokedAt:        t.RevokedAt,
		AllowedTypes:     allowed,
		TopicsRestricted: t.TopicsRestricted,
		AllowedTopics:    allowedTopics,
	}
}

func feedPageFromEntity(p entities.FeedPage) FeedPageResponse {
	items := make([]TickResponse, len(p.Items))
	for i, item := range p.Items {
		items[i] = TickFromEntity(item)
	}
	active := make([]TickResponse, len(p.Active))
	for i, item := range p.Active {
		active[i] = TickFromEntity(item)
	}
	decisions := make([]TickResponse, len(p.Decisions))
	for i, item := range p.Decisions {
		decisions[i] = TickFromEntity(item)
	}
	var ranges []FeedDateRangeResponse
	if p.DateRanges != nil {
		ranges = make([]FeedDateRangeResponse, len(p.DateRanges))
		for i, r := range p.DateRanges {
			ranges[i] = FeedDateRangeResponse{From: r.From, Until: r.Until}
		}
	}
	return FeedPageResponse{
		EventSequence:   p.EventSequence,
		HistoryRevision: p.HistoryRevision,
		FilterKey:       p.FilterKey,
		Items:           items,
		Active:          active,
		Decisions:       decisions,
		NextCursor:      p.NextCursor,
		DateRanges:      ranges,
		TimeZone:        p.TimeZone,
		FailedCutoff:    p.FailedCutoff,
	}
}

// FeedParamsFromQuery decodes raw HTTP query strings into typed entities.FeedParams.
func FeedParamsFromQuery(q FeedRequestQuery) (entities.FeedParams, error) {
	var limit int
	if q.Limit != "" {
		parsed, err := strconv.Atoi(q.Limit)
		if err != nil || parsed <= 0 {
			return entities.FeedParams{}, entities.InvalidInput("feed limit must be between 1 and 100")
		}
		limit = parsed
	}
	topics, err := decodeQueryJSONList(q.Topics, 30, 64, "topics")
	if err != nil {
		return entities.FeedParams{}, err
	}
	tickers, err := decodeQueryJSONList(q.Tickers, 50, 64, "tickers")
	if err != nil {
		return entities.FeedParams{}, err
	}
	rawTypes, err := decodeQueryJSONList(q.Types, 3, 12, "types")
	if err != nil {
		return entities.FeedParams{}, err
	}
	var types []entities.TickType
	if rawTypes != nil {
		types = make([]entities.TickType, len(rawTypes))
		for i, kind := range rawTypes {
			types[i] = entities.TickType(kind)
		}
	}
	return entities.FeedParams{
		Limit:      limit,
		Cursor:     q.Cursor,
		From:       q.From,
		To:         q.To,
		Topics:     topics,
		Tickers:    tickers,
		Types:      types,
		ActiveOnly: q.ActiveOnly,
	}, nil
}

// topicFilterValue preserves the first topics parameter and rejects invalid
// encodings without changing how the endpoints handle unrelated parameters.
func topicFilterValue(rawQuery string) (string, error) {
	for part := range strings.SplitSeq(rawQuery, "&") {
		name, _, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(name)
		if err != nil || key != "topics" {
			continue
		}
		values, err := url.ParseQuery(part)
		value := values.Get("topics")
		if err != nil || value == "" {
			return "", entities.InvalidInput("invalid topics filter")
		}
		return value, nil
	}
	return "", nil
}

func decodeQueryJSONList(raw string, maxCount, maxLength int, name string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var values []*string
	maxBytes := max(8192, maxCount*(maxLength*6+3)+2)
	if len(raw) > maxBytes || json.Unmarshal([]byte(raw), &values) != nil || values == nil {
		return nil, entities.InvalidInput("invalid " + name + " filter")
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil {
			return nil, entities.InvalidInput("invalid " + name + " filter")
		}
		result = append(result, *value)
	}
	return result, nil
}

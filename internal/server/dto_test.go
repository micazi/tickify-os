package server

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func ptrTo[T any](v T) *T { return &v }

func marshalMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTickFromEntityNotification(t *testing.T) {
	tick := entities.Tick{
		ID: "n1", EventSequence: 7, TickerID: "t1", TickerName: "Backups", Type: entities.TickNotification,
		Title: "Done", Message: "All good", ImageURL: "https://example.com/i.png", Priority: entities.PriorityHigh,
		Topics: []string{"backup"}, URL: "https://example.com", CreatedAt: "2026-11-29T12:00:00Z", UpdatedAt: "2026-11-29T12:00:00Z",
	}
	got := TickFromEntity(tick)
	want := TickResponse{
		ID: "n1", EventSequence: 7, TickerID: "t1", TickerName: "Backups", Type: "notification", Title: "Done", Message: "All good",
		ImageURL: "https://example.com/i.png", Priority: "high", Topics: []string{"backup"}, URL: "https://example.com",
		CreatedAt: "2026-11-29T12:00:00Z", UpdatedAt: "2026-11-29T12:00:00Z",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// BR-003: a Notification carries no status or sub-object details on the wire.
	body := marshalMap(t, got)
	for _, key := range []string{"progress", "decision", "status"} {
		if _, ok := body[key]; ok {
			t.Errorf("notification JSON contains %q: %v", key, body)
		}
	}
}

func TestTickFromEntityProgressWithChildren(t *testing.T) {
	parentID := "p1"
	tick := entities.Tick{ID: "p1", Type: entities.TickProgress, Priority: entities.PriorityNormal, Progress: &entities.ProgressDetails{
		ExternalID: "job", ProgressType: entities.ProgressRaw, RawTotal: ptrTo(int64(10)), RawCurrent: ptrTo(int64(4)), Percentage: 40,
		Status: entities.ProgressOngoing, Sequence: 3, InactivityTimeoutSeconds: 600, LastActivityAt: "2026-11-29T12:00:00Z",
		Children: []entities.Tick{{ID: "c1", Type: entities.TickProgress, Priority: entities.PriorityNormal, Progress: &entities.ProgressDetails{
			ExternalID: "job.a", ParentID: &parentID, ProgressType: entities.ProgressRaw, RawTotal: ptrTo(int64(4)), RawCurrent: ptrTo(int64(4)),
			Percentage: 100, Status: entities.ProgressCompleted, Sequence: 2,
		}}},
	}}
	got := TickFromEntity(tick)
	if got.Progress == nil || got.Decision != nil {
		t.Fatalf("unexpected details: %+v", got)
	}
	p := got.Progress
	if p.ExternalID != "job" || p.ProgressType != "raw" || *p.RawTotal != 10 || *p.RawCurrent != 4 || p.Percentage != 40 || p.Status != "ongoing" ||
		p.Sequence != 3 || p.InactivityTimeoutSeconds != 600 || p.ParentID != nil || len(p.Children) != 1 {
		t.Fatalf("unexpected progress: %+v", p)
	}
	child := p.Children[0]
	if child.ID != "c1" || child.Progress == nil || child.Progress.ExternalID != "job.a" || *child.Progress.ParentID != "p1" || child.Progress.Status != "completed" {
		t.Fatalf("unexpected child: %+v", child)
	}
	if child.Progress.Children != nil {
		t.Fatal("a leaf child must not serialize a children array")
	}

	body := marshalMap(t, TickFromEntity(entities.Tick{ID: "p2", Type: entities.TickProgress, Progress: &entities.ProgressDetails{ProgressType: entities.ProgressPercentage, Percentage: 0}}))
	progress := body["progress"].(map[string]any)
	if progress["percentage"] != float64(0) {
		t.Errorf("zero percentage must be serialized explicitly: %v", progress)
	}
	if _, ok := progress["children"]; ok {
		t.Errorf("empty children must be omitted: %v", progress)
	}
}

func TestTickFromEntityDecision(t *testing.T) {
	chosen, actor, reason, at := "yes", "operator", "human_choice", "2026-11-29T12:01:00Z"
	tick := entities.Tick{ID: "d1", Type: entities.TickDecision, Decision: &entities.DecisionDetails{
		RequestID: "deploy", Await: true, TimeoutSeconds: ptrTo(int64(120)), DeadlineAt: "2026-11-29T12:02:00Z",
		Options: []entities.DecisionOption{{ID: "yes", Label: "Deploy"}, {ID: "no", Label: "Abort"}}, DefaultOption: ptrTo("no"),
		Status: entities.DecisionChosen, SelectedOption: &chosen, ResolvedBy: &actor, ResolutionReason: &reason, ResolvedAt: &at,
		Audit: []entities.DecisionAuditEvent{{Event: "created", Actor: "ticker", At: "2026-11-29T12:00:00Z"}, {Event: "chosen", Actor: "operator", OptionID: &chosen, At: at}},
	}}
	d := TickFromEntity(tick).Decision
	if d == nil || d.RequestID != "deploy" || !d.Await || *d.TimeoutSeconds != 120 || d.Status != "chosen" || *d.SelectedOption != "yes" ||
		*d.DefaultOption != "no" || *d.ResolvedBy != "operator" || *d.ResolutionReason != "human_choice" || *d.ResolvedAt != at {
		t.Fatalf("unexpected decision: %+v", d)
	}
	if !reflect.DeepEqual(d.Options, []DecisionOption{{ID: "yes", Label: "Deploy"}, {ID: "no", Label: "Abort"}}) {
		t.Fatalf("unexpected options: %+v", d.Options)
	}
	if len(d.Audit) != 2 || d.Audit[0].OptionID != nil || *d.Audit[1].OptionID != "yes" || d.Audit[1].Event != "chosen" {
		t.Fatalf("unexpected audit: %+v", d.Audit)
	}

	// An unresolved Decision serializes explicit nulls and empty arrays rather than omitting them.
	pending := marshalMap(t, TickFromEntity(entities.Tick{ID: "d2", Type: entities.TickDecision, Decision: &entities.DecisionDetails{Status: entities.DecisionAwaiting}}))
	decision := pending["decision"].(map[string]any)
	for _, key := range []string{"default_option", "selected_option", "resolved_by", "resolution_reason", "resolved_at"} {
		if value, ok := decision[key]; !ok || value != nil {
			t.Errorf("%s = %v (present=%t), want explicit null", key, value, ok)
		}
	}
	for _, key := range []string{"options", "audit"} {
		if list, ok := decision[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want []", key, decision[key])
		}
	}
}

func TestTickerAndFeedMapping(t *testing.T) {
	ticker := tickerFromEntity(entities.Ticker{ID: "t1", Name: "CI", Description: "Builds", KeyPrefix: "tk_live_abcdefgh", CreatedAt: "c", RevokedAt: "r",
		AllowedTypes: []entities.TickType{entities.TickDecision, entities.TickProgress}})
	if !reflect.DeepEqual(ticker, TickerResponse{ID: "t1", Name: "CI", Description: "Builds", KeyPrefix: "tk_live_abcdefgh", CreatedAt: "c", RevokedAt: "r", AllowedTypes: []string{"decision", "progress"}, AllowedTopics: []string{}}) {
		t.Fatalf("unexpected ticker: %+v", ticker)
	}
	// The Ticker list response never carries key material.
	for key := range marshalMap(t, ticker) {
		if strings.Contains(key, "key") && key != "key_prefix" {
			t.Errorf("Ticker response exposes %q", key)
		}
	}
	if list, ok := marshalMap(t, tickerFromEntity(entities.Ticker{}))["allowed_types"].([]any); !ok || len(list) != 0 {
		t.Error("allowed_types must serialize as an empty array")
	}

	page := feedPageFromEntity(entities.FeedPage{
		EventSequence: 9, Items: []entities.Tick{{ID: "a"}}, NextCursor: "cursor", TimeZone: "Europe/Rome", FailedCutoff: "cut",
		DateRanges: []entities.FeedDateRange{{From: "f", Until: "u"}},
	})
	if page.EventSequence != 9 || len(page.Items) != 1 || page.Items[0].ID != "a" || page.NextCursor != "cursor" || page.TimeZone != "Europe/Rome" ||
		page.FailedCutoff != "cut" || !reflect.DeepEqual(page.DateRanges, []FeedDateRangeResponse{{From: "f", Until: "u"}}) {
		t.Fatalf("unexpected page: %+v", page)
	}
	empty := marshalMap(t, feedPageFromEntity(entities.FeedPage{}))
	for _, key := range []string{"items", "active", "decisions"} {
		if list, ok := empty[key].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %#v, want []", key, empty[key])
		}
	}

	account := accountFromEntity(entities.AccountSummary{Username: "admin", Language: "it", ThemeMode: "dark", TimeZone: "UTC", TOTPEnabled: true, RecoveryCodesRemaining: 8})
	if account != (accountResponse{Username: "admin", Language: "it", ThemeMode: "dark", TimeZone: "UTC", TOTPEnabled: true, RecoveryCodesRemaining: 8}) {
		t.Fatalf("unexpected account: %+v", account)
	}
	appearance := appearanceFromEntity(entities.Appearance{LightPrimary: "#111111", DarkPrimary: "#eeeeee", LightContent: "#ffffff", DarkContent: "#000000", LightLogo: true, Version: 3})
	if appearance != (appearanceResponse{LightPrimary: "#111111", DarkPrimary: "#eeeeee", LightContent: "#ffffff", DarkContent: "#000000", LightLogo: true, Version: 3}) {
		t.Fatalf("unexpected appearance: %+v", appearance)
	}
}

func TestRequestDTOMapping(t *testing.T) {
	content := contentFromDTO(NotificationTickRequest{Title: "T", Message: "M", Priority: "urgent", ImageURL: "https://i", Topics: []string{"x"}, URL: "https://u"})
	if !reflect.DeepEqual(content, entities.Content{Title: "T", Message: "M", Priority: entities.PriorityUrgent, ImageURL: "https://i", Topics: []string{"x"}, URL: "https://u"}) {
		t.Fatalf("unexpected content: %+v", content)
	}

	// Omitted optional progress fields stay nil so updates leave stored values untouched.
	sparse := progressInputFromDTO(ProgressTickRequest{Sequence: 2})
	if sparse.Title != nil || sparse.Priority != nil || sparse.Topics != nil || sparse.RawCurrent != nil || sparse.Children != nil || sparse.Sequence != 2 {
		t.Fatalf("sparse update gained values: %+v", sparse)
	}
	full := progressInputFromDTO(ProgressTickRequest{
		Title: ptrTo("Job"), Priority: ptrTo("high"), Topics: &[]string{"ops"}, Sequence: 1, ProgressType: "raw", RawTotal: ptrTo(int64(10)),
		Status: "ongoing", InactivityTimeoutSeconds: ptrTo(int64(0)),
		Children: []ProgressChildRequest{{ID: "a", Title: "A", Priority: "urgent", RawTotal: ptrTo(int64(5))}, {ID: "b", Title: "B", Allocation: ptrTo(50.0)}},
	})
	if *full.Title != "Job" || *full.Priority != entities.PriorityHigh || full.ProgressType != entities.ProgressRaw || full.Status != entities.ProgressOngoing ||
		*full.InactivityTimeoutSeconds != 0 || len(full.Children) != 2 || full.Children[0].Priority != entities.PriorityUrgent ||
		*full.Children[0].RawTotal != 5 || *full.Children[1].Allocation != 50 {
		t.Fatalf("unexpected progress input: %+v", full)
	}

	decision := decisionInputFromDTO(DecisionTickRequest{RequestID: "r", Title: "Deploy?", Priority: "high", Options: []DecisionOption{{ID: "y", Label: "Yes"}},
		DefaultOption: ptrTo("y"), TimeoutSeconds: ptrTo(int64(30))})
	if decision.RequestID != "r" || decision.Priority != entities.PriorityHigh || !reflect.DeepEqual(decision.Options, []entities.DecisionOption{{ID: "y", Label: "Yes"}}) ||
		*decision.DefaultOption != "y" || *decision.TimeoutSeconds != 30 || decision.DeadlineAt != nil {
		t.Fatalf("unexpected decision input: %+v", decision)
	}
	if decisionInputFromDTO(DecisionTickRequest{}).Options != nil {
		t.Error("omitted options must stay nil for validation")
	}
}

func TestFeedParamsFromQuery(t *testing.T) {
	got, err := FeedParamsFromQuery(FeedRequestQuery{
		Limit: "25", Cursor: "c", From: "2026-11-01", To: "2026-11-29", Topics: `["a,b","ops"]`, Tickers: `["t1"]`, Types: `["progress","decision"]`, ActiveOnly: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := entities.FeedParams{Limit: 25, Cursor: "c", From: "2026-11-01", To: "2026-11-29", Topics: []string{"a,b", "ops"}, Tickers: []string{"t1"},
		Types: []entities.TickType{entities.TickProgress, entities.TickDecision}, ActiveOnly: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if empty, err := FeedParamsFromQuery(FeedRequestQuery{}); err != nil || !reflect.DeepEqual(empty, entities.FeedParams{}) {
		t.Fatalf("empty query = %+v, %v", empty, err)
	}

	for name, q := range map[string]FeedRequestQuery{
		"non-numeric limit":    {Limit: "ten"},
		"zero limit":           {Limit: "0"},
		"negative limit":       {Limit: "-5"},
		"topics not JSON":      {Topics: "ops"},
		"topics JSON null":     {Topics: "null"},
		"topics object":        {Topics: `{"a":1}`},
		"topic null element":   {Topics: `["ok",null]`},
		"topic number":         {Topics: `[1]`},
		"tickers not a list":   {Tickers: `"t1"`},
		"types oversize input": {Types: `["` + strings.Repeat("x", 9000) + `"]`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := FeedParamsFromQuery(q); !errors.Is(err, entities.ErrInvalidInput) {
				t.Fatalf("error = %v, want ErrInvalidInput", err)
			}
		})
	}
}

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/usecases"
	"github.com/micazi/tickify-os/internal/server"
)

type feedPageResponse struct {
	FilterKey       string `json:"filter_key"`
	HistoryRevision int64  `json:"history_revision"`
	EventSequence   int64  `json:"event_sequence"`
	Items           []Tick `json:"items"`
	Active          []Tick `json:"active"`
	Decisions       []Tick `json:"decisions"`
	NextCursor      string `json:"next_cursor"`
}

func readFeedPage(t *testing.T, s *Server, cookie *http.Cookie, params url.Values) feedPageResponse {
	t.Helper()
	w := request(t, s, "GET", "/api/v1/feed?"+params.Encode(), nil, cookie, "")
	if w.Code != 200 {
		t.Fatalf("feed status = %d: %s", w.Code, w.Body)
	}
	return decode[feedPageResponse](t, w)
}

func insertFeedNotification(t *testing.T, s *Server, ticker, id string, when time.Time, topics ...string) {
	t.Helper()
	ctx := context.Background()
	tx, err := s.store.DB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	topicsJSON, _ := json.Marshal(topics)
	if len(topics) == 0 || string(topicsJSON) == "" {
		topicsJSON = []byte("[]")
	}
	ts := when.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO ticks(id,ticker_id,type,title,message,image_url,priority,topics_json,url,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		id, ticker, "notification", id, "", "", "normal", string(topicsJSON), "", ts, ts); err != nil {
		t.Fatal(err)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO tick_events(tick_id,created_at) VALUES(?,?)`, id, ts)
	if err != nil {
		t.Fatal(err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ticks SET event_sequence=? WHERE id=?`, seq, id); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func feedIDs(ticks []Tick) []string {
	ids := make([]string, 0, len(ticks))
	for _, tick := range ticks {
		ids = append(ids, tick.ID)
	}
	return ids
}

func TestFeedCursorUsesCreationTimeAndStableTies(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, _ := createTicker(t, s, cookie)
	start := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	insertFeedNotification(t, s, ticker, "tied-a", start.Add(time.Nanosecond))
	insertFeedNotification(t, s, ticker, "tied-b", start.Add(time.Nanosecond))
	insertFeedNotification(t, s, ticker, "second-boundary", start)
	first := readFeedPage(t, s, cookie, url.Values{"limit": {"1"}})
	if got := feedIDs(first.Items); !reflect.DeepEqual(got, []string{"tied-b"}) || first.NextCursor == "" {
		t.Fatalf("first page = %v, cursor = %q", got, first.NextCursor)
	}
	insertFeedNotification(t, s, ticker, "new", start.Add(time.Second))
	second := readFeedPage(t, s, cookie, url.Values{"limit": {"2"}, "cursor": {first.NextCursor}})
	if got := feedIDs(second.Items); !reflect.DeepEqual(got, []string{"tied-a", "second-boundary"}) || second.NextCursor != "" {
		t.Fatalf("second page = %v, cursor = %q", got, second.NextCursor)
	}
}

func TestFeedFiltersBeforePagingAndUsesAccountCalendar(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	ticker, _ := createTicker(t, s, cookie)
	other, _ := createTicker(t, s, cookie)
	if _, err := s.useCases.Admin.UpdatePreferences(context.Background(), "en", "system", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		id     string
		ticker string
		stamp  string
		topics []string
	}{
		{"previous-day", ticker, "2026-03-08T04:59:59.999999999Z", []string{"ops"}},
		{"open", ticker, "2026-03-08T05:00:00Z", []string{"ops"}},
		{"inside", ticker, "2026-03-09T03:59:59.999999999Z", []string{"ci,build"}},
		{"next-day", ticker, "2026-03-09T04:00:00Z", []string{"ops"}},
		{"case-variant", ticker, "2026-03-09T03:59:59.999999999Z", []string{"OPS"}},
		{"wrong-ticker", other, "2026-03-09T03:59:59.999999999Z", []string{"ops"}},
		{"no-topics", ticker, "2026-03-09T03:59:59.999999999Z", nil},
	}
	for _, c := range cases {
		stamp, err := time.Parse(time.RFC3339Nano, c.stamp)
		if err != nil {
			t.Fatal(err)
		}
		insertFeedNotification(t, s, c.ticker, c.id, stamp, c.topics...)
	}
	params := url.Values{
		"limit": {"1"}, "from": {"2026-03-08"}, "to": {"2026-03-08"},
		"topics": {`["ops","ci,build"]`}, "tickers": {`["` + ticker + `"]`}, "types": {`["notification"]`},
	}
	first := readFeedPage(t, s, cookie, params)
	if got := feedIDs(first.Items); !reflect.DeepEqual(got, []string{"inside"}) || first.NextCursor == "" {
		t.Fatalf("first page = %v, cursor = %q", got, first.NextCursor)
	}
	params.Set("cursor", first.NextCursor)
	second := readFeedPage(t, s, cookie, params)
	if got := feedIDs(second.Items); !reflect.DeepEqual(got, []string{"case-variant"}) || second.NextCursor == "" {
		t.Fatalf("second page = %v, cursor = %q", got, second.NextCursor)
	}
	params.Set("cursor", second.NextCursor)
	third := readFeedPage(t, s, cookie, params)
	if got := feedIDs(third.Items); !reflect.DeepEqual(got, []string{"open"}) || third.NextCursor != "" {
		t.Fatalf("third page = %v, cursor = %q", got, third.NextCursor)
	}
	if _, err := s.useCases.Admin.UpdatePreferences(context.Background(), "en", "system", "UTC"); err != nil {
		t.Fatal(err)
	}
	if w := request(t, s, "GET", "/api/v1/feed?"+params.Encode(), nil, cookie, ""); w.Code != 409 {
		t.Fatalf("cursor reused for a different time zone: %d", w.Code)
	}
	if _, err := s.useCases.Admin.UpdatePreferences(context.Background(), "en", "system", "America/New_York"); err != nil {
		t.Fatal(err)
	}
	params.Set("topics", `["ops"]`)
	if w := request(t, s, "GET", "/api/v1/feed?"+params.Encode(), nil, cookie, ""); w.Code != 409 {
		t.Fatalf("cursor reused for different filters: %d", w.Code)
	}
}

func TestFeedSeparatesActionableTicksAndContinuation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	if w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": "ops"}, cookie, ""); w.Code != 201 {
		t.Fatalf("create topic ops: %d %s", w.Code, w.Body)
	}
	ticker, key := createTicker(t, s, cookie)
	for _, id := range []string{"work", "work.child"} {
		body := map[string]any{"title": id, "progress_type": "percentage", "sequence": 1}
		if id == "work" {
			body["topics"] = []string{"ops"}
		}
		if id == "work.child" {
			body["allocation"] = 50
		}
		if w := request(t, s, "PUT", "/api/v1/progress/"+id, body, nil, key); w.Code != 201 {
			t.Fatalf("progress %q: %d %s", id, w.Code, w.Body)
		}
	}
	for _, id := range []string{"one", "two"} {
		insertFeedNotification(t, s, ticker, id, time.Now(), "ops")
	}
	params := url.Values{"limit": {"1"}, "topics": {`["ops"]`}}
	first := readFeedPage(t, s, cookie, params)
	if len(first.Active) != 1 || len(first.Active[0].Progress.Children) != 1 || len(first.Items) != 1 || first.Items[0].Type != "notification" {
		t.Fatalf("first page = %+v", first)
	}
	params.Set("cursor", first.NextCursor)
	second := readFeedPage(t, s, cookie, params)
	if len(second.Active) != 0 || len(second.Decisions) != 0 || len(second.Items) != 1 || second.Items[0].Type != "notification" || second.NextCursor != "" {
		t.Fatalf("continuation = %+v", second)
	}
	excluded := readFeedPage(t, s, cookie, url.Values{"types": {`["decision"]`}})
	if len(excluded.Active) != 0 || len(excluded.Items) != 0 || len(excluded.Decisions) != 0 {
		t.Fatalf("wrong type = %+v", excluded)
	}
}

func TestFeedValidationAndRemovedLabelsRoute(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	for _, query := range []string{"cursor=bad", "from=2026-02-30", "from=2026-03-09&to=2026-03-08", "limit=0", "limit=101", "types=%5B%22other%22%5D", "topics=", "topics=%ZZ", "topics=[];", "topics=null", "topics=%5B%22%22%5D", "topics=%5B%22%20%20%20%22%5D"} {
		if w := request(t, s, "GET", "/api/v1/feed?"+query, nil, cookie, ""); w.Code != 400 {
			t.Errorf("query %q: got %d: %s", query, w.Code, w.Body)
		}
	}
	if w := request(t, s, "GET", "/api/v1/feed?%74opics=%5B%22ci%3Bbuild%22%5D", nil, cookie, ""); w.Code != 200 {
		t.Fatalf("escaped Topic filter status = %d: %s", w.Code, w.Body)
	}
	if w := request(t, s, "GET", "/api/v1/feed/labels?q=ops", nil, cookie, ""); w.Code != 404 {
		t.Fatalf("removed /api/v1/feed/labels status = %d, want 404", w.Code)
	}
}

func TestFeedDatesHandleSkippedAndRepeatedMidnight(t *testing.T) {
	t.Run("skipped day", func(t *testing.T) {
		location, err := time.LoadLocation("Pacific/Apia")
		if err != nil {
			t.Fatal(err)
		}
		query, err := usecases.BuildFeedQuery(entities.FeedParams{From: "2011-12-30", To: "2011-12-30"}, location)
		ranges := query.Filters.Dates
		if err != nil || ranges == nil || len(ranges) != 0 {
			t.Fatalf("ranges = %#v, err = %v", ranges, err)
		}
	})
	t.Run("repeated midnight", func(t *testing.T) {
		location, err := time.LoadLocation("America/St_Johns")
		if err != nil {
			t.Fatal(err)
		}
		query, err := usecases.BuildFeedQuery(entities.FeedParams{From: "2009-11-01", To: "2009-11-01"}, location)
		want := []entities.FeedDateRange{
			{From: "2009-11-01T02:30:00.000000000Z", Until: "2009-11-01T02:31:00.000000000Z"},
			{From: "2009-11-01T03:30:00.000000000Z", Until: "2009-11-02T03:30:00.000000000Z"},
		}
		ranges := query.Filters.Dates
		if err != nil || !reflect.DeepEqual(ranges, want) {
			t.Fatalf("ranges = %#v, err = %v", ranges, err)
		}
	})
}

func TestFeedTopicFilterAcceptsEscapedPunctuationAndSpaceValues(t *testing.T) {
	want := []string{"ci,build", "home lab"}
	for i := 0; i < 28; i++ {
		want = append(want, fmt.Sprintf("topic-%02d", i))
	}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	params, err := server.FeedParamsFromQuery(server.FeedRequestQuery{Topics: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	query, err := usecases.BuildFeedQuery(params, time.UTC)
	if err != nil || len(query.Filters.Topics) != 30 {
		t.Fatalf("maximum-size filter rejected distinct valid topics: len=%d err=%v", len(query.Filters.Topics), err)
	}
	for _, bad := range []string{`[""]`, `["   "]`} {
		badParams, err := server.FeedParamsFromQuery(server.FeedRequestQuery{Topics: bad})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := usecases.BuildFeedQuery(badParams, time.UTC); !errors.Is(err, entities.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for %s, got %v", bad, err)
		}
	}
}

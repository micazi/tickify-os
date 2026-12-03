package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/server"
)

func TestManagedTopicsAndTickerAllowlists(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	admin := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(t, s, method, path, body, cookie, "")
		if w.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	const topics = "/api/v1/topics"
	if w := request(t, s, "GET", topics, nil, nil, ""); w.Code != 401 {
		t.Fatalf("unauthenticated Topics status = %d", w.Code)
	}
	for _, name := range []string{" ", "..", "a/b", strings.Repeat("é", 65)} {
		admin("POST", topics, map[string]any{"name": name}, 400)
	}
	admin("POST", topics, map[string]any{"name": "ops", "description": strings.Repeat("é", 2001)}, 400)
	created := decode[server.TopicResponse](t, admin("POST", topics, map[string]any{"name": " Café, build ", "description": " Jobs "}, 201))
	if created.Name != "Café, build" || created.Description != "Jobs" || created.CreatedAt == "" {
		t.Fatalf("Topic = %+v", created)
	}
	admin("POST", topics, map[string]any{"name": "CAFÉ, BUILD"}, 409)
	admin("POST", topics, map[string]any{"name": "Other"}, 201)
	list := decode[struct{ Topics []server.TopicResponse }](t, admin("GET", topics, nil, 200))
	if len(list.Topics) != 2 || list.Topics[0] != created {
		t.Fatalf("Topics = %+v", list.Topics)
	}

	const tickers = "/api/v1/tickers"
	restricted := decode[struct {
		Ticker
		Key string
	}](t, admin("POST", tickers, map[string]any{"name": "Restricted", "allowed_topics": []string{"CAFÉ, BUILD", created.Name}}, 201))
	if !restricted.TopicsRestricted || !reflect.DeepEqual(restricted.AllowedTopics, []string{created.Name}) {
		t.Fatalf("restricted Ticker = %+v", restricted.Ticker)
	}
	update := tickers + "/" + restricted.ID + "/topics"
	admin("PUT", update, map[string]any{"topics_restricted": false, "allowed_topics": []string{created.Name}}, 400)
	admin("PUT", update, map[string]any{"topics_restricted": true, "allowed_topics": []string{"missing"}}, 400)
	for _, body := range []map[string]any{
		{"allowed_topics": []string{}},
		{"topics_restricted": nil, "allowed_topics": []string{}},
		{"topics_restricted": false, "allowed_topics": nil},
	} {
		w := request(t, s, "PUT", update, body, cookie, "")
		if w.Code != 400 && w.Code != 422 {
			t.Fatalf("invalid update = %d: %s", w.Code, w.Body)
		}
	}
	admin("PUT", tickers+"/missing/topics", map[string]any{"topics_restricted": true}, 404)
	updated := decode[Ticker](t, admin("PUT", update, map[string]any{"topics_restricted": true, "allowed_topics": []string{created.Name}}, 200))
	if !updated.TopicsRestricted || !reflect.DeepEqual(updated.AllowedTopics, restricted.AllowedTopics) {
		t.Fatalf("updated Ticker = %+v", updated)
	}

	_, unrestrictedKey := createTickerWithTypes(t, s, cookie, "Unrestricted", []string{"notification"})
	notify := func(key string, names []string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]any{"title": "Build"}
		if names != nil {
			body["topics"] = names
		}
		w := request(t, s, "POST", "/api/v1/notify", body, nil, key)
		if w.Code != status {
			t.Fatalf("notify with %q = %d, want %d: %s", names, w.Code, status, w.Body)
		}
		return w
	}
	var forbiddenDetail string
	for i, names := range [][]string{nil, {"Other"}, {"missing"}, {created.Name, "Other"}} {
		w := notify(restricted.Key, names, 403)
		detail := decode[struct{ Detail string }](t, w).Detail
		if i == 0 {
			forbiddenDetail = detail
		}
		if detail != forbiddenDetail {
			t.Fatalf("forbidden detail %q differs from %q", detail, forbiddenDetail)
		}
	}
	notify(unrestrictedKey, nil, 201)
	notify(unrestrictedKey, []string{"missing"}, 400)
	tick := decode[Tick](t, notify(restricted.Key, []string{"CAFÉ, BUILD", created.Name}, 201))
	if !reflect.DeepEqual(tick.Topics, []string{created.Name}) {
		t.Fatalf("Tick topics = %q", tick.Topics)
	}
	query := url.Values{"topics": {`["CAFÉ, BUILD"]`}}
	for _, deleted := range []bool{false, true} {
		if deleted {
			path := topics + "/" + url.PathEscape("CAFÉ, BUILD")
			admin("DELETE", path, nil, 204)
			admin("DELETE", path, nil, 404)
		}
		page := readFeedPage(t, s, cookie, query)
		if len(page.Items) != 1 || page.Items[0].ID != tick.ID || !reflect.DeepEqual(page.Items[0].Topics, tick.Topics) {
			t.Fatalf("feed after deletion=%v: %+v", deleted, page.Items)
		}
	}
	tickerList := decode[struct{ Tickers []Ticker }](t, admin("GET", tickers, nil, 200))
	for _, ticker := range tickerList.Tickers {
		if ticker.ID == restricted.ID && (!ticker.TopicsRestricted || ticker.AllowedTopics == nil || len(ticker.AllowedTopics) != 0) {
			t.Fatalf("Ticker after deletion = %+v", ticker)
		}
	}
	notify(restricted.Key, nil, 403)
	notify(restricted.Key, []string{created.Name}, 403)
	notify(unrestrictedKey, []string{created.Name}, 400)
	admin("DELETE", tickers+"/"+restricted.ID, nil, 204)
	admin("PUT", update, map[string]any{"topics_restricted": false}, 409)
}

func TestProgressAndDecisionTopicsSurviveTopicDeletion(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": "Équipe"}, cookie, "")
	if w.Code != 201 {
		t.Fatalf("create Topic = %d: %s", w.Code, w.Body)
	}
	ticker, key := createTickerWithTypes(t, s, cookie, "Publisher", []string{"progress", "decision"})
	w = request(t, s, "PUT", "/api/v1/tickers/"+ticker.ID+"/topics", map[string]any{"topics_restricted": true, "allowed_topics": []string{"Équipe"}}, cookie, "")
	if w.Code != 200 {
		t.Fatalf("restrict Ticker = %d: %s", w.Code, w.Body)
	}
	progress := map[string]any{"title": "Build", "progress_type": "percentage", "sequence": 1, "topics": []string{"ÉQUIPE"}}
	const path = "/api/v1/progress/build"
	contractCall(t, s, "PUT", path, progress, key, 201)
	child := map[string]any{"title": "Step", "sequence": 1, "allocation": 100, "topics": []string{"Équipe"}}
	contractCall(t, s, "PUT", path+".child", child, key, 400)
	delete(child, "topics")
	contractCall(t, s, "PUT", path+".child", child, key, 201)
	child["topics"] = []string{"Équipe"}
	contractCall(t, s, "PUT", path+".child", child, key, 400)
	decision := decisionBody("topics-replay")
	decision["topics"] = []string{"ÉQUIPE"}
	contractCall(t, s, "POST", "/api/v1/decide", decision, key, 201)
	query := url.Values{"topics": {`["éQUIPE"]`}}
	for _, deleted := range []bool{false, true} {
		if deleted {
			w = request(t, s, "DELETE", "/api/v1/topics/"+url.PathEscape("Équipe"), nil, cookie, "")
			if w.Code != 204 {
				t.Fatalf("delete Topic = %d: %s", w.Code, w.Body)
			}
		}
		page := readFeedPage(t, s, cookie, query)
		if len(page.Active) != 1 || len(page.Decisions) != 1 {
			t.Fatalf("active and awaiting feed after deletion=%v: %+v", deleted, page)
		}
	}
	contractCall(t, s, "PUT", path, progress, key, 200)
	contractCall(t, s, "POST", "/api/v1/decide", decision, key, 200)
	decision["title"] = "Changed"
	contractCall(t, s, "POST", "/api/v1/decide", decision, key, 409)
	decision["request_id"] = "new-request"
	contractCall(t, s, "POST", "/api/v1/decide", decision, key, 403)

	progress["sequence"] = 2
	progress["topics"] = []string{}
	contractCall(t, s, "PUT", path, progress, key, 409)
	progress["topics"] = []string{"équipe"}
	contractCall(t, s, "PUT", path, progress, key, 200)
	progress["sequence"] = 3
	delete(progress, "topics")
	updated := contractCall(t, s, "PUT", path, progress, key, 200)
	if !reflect.DeepEqual(updated["topics"], []any{"Équipe"}) {
		t.Fatalf("historical topics = %+v", updated["topics"])
	}
}

func TestTopicFilteredStreamOverHTTP(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := createTickerWithTypes(t, s, cookie, "Publisher", []string{"notification"})
	w := request(t, s, "POST", "/api/v1/topics", map[string]any{"name": "Café"}, cookie, "")
	if w.Code != 201 {
		t.Fatalf("create Topic = %d: %s", w.Code, w.Body)
	}
	host := httptest.NewServer(s.Handler())
	defer host.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	query := url.Values{"topics": {`["CAFÉ"]`}}
	req, err := http.NewRequestWithContext(ctx, "GET", host.URL+"/api/v1/stream?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	res, err := host.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream status = %d, content type = %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for range 24 {
		contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Unmatched"}, key, 201)
	}
	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Matched", "topics": []string{"café"}}, key, 201)
	line, err := readFirstSSEDataLine(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	data, ok := strings.CutPrefix(line, "data: ")
	var tick Tick
	if !ok || json.Unmarshal([]byte(data), &tick) != nil || tick.Title != "Matched" {
		t.Fatalf("unexpected first event: %q", line)
	}
}

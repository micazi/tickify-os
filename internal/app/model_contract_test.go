package app

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

func contractTicker(t *testing.T, s *Server, allowed any) (string, string) {
	t.Helper()
	w := accountRequest(t, s, http.MethodPost, "/api/v1/tickers", map[string]any{"name": "Backup", "description": "Nightly server backups", "allowed_types": allowed}, login(t, s))
	if w.Code != 201 {
		t.Fatalf("create ticker: %d %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body["id"].(string), body["key"].(string)
}
func contractCall(t *testing.T, s *Server, method, path string, body any, key string, status int) map[string]any {
	t.Helper()
	w := request(t, s, method, path, body, nil, key)
	if w.Code != status {
		t.Fatalf("%s %s: want %d got %d %s", method, path, status, w.Code, w.Body.String())
	}
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}
func details(t *testing.T, body map[string]any, kind string) map[string]any {
	t.Helper()
	v, ok := body[kind].(map[string]any)
	if !ok {
		t.Fatalf("missing %s: %+v", kind, body)
	}
	return v
}

func TestContractTickerAndNotification(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	_, key := contractTicker(t, s, []string{"notification"})
	tick := contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Finished", "image_url": "https://example.com/image.png"}, key, 201)
	if tick["type"] != "notification" || tick["title"] != "Finished" || tick["priority"] != "normal" || tick["status"] != nil {
		t.Fatalf("notification: %+v", tick)
	}
	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"message": "missing title"}, key, 422)
	for _, priority := range []string{"high", "urgent"} {
		contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Alert", "priority": priority}, key, 201)
	}
	for _, priority := range []string{"low", "critical", "unknown"} {
		contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Alert", "priority": priority}, key, 400)
	}
	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": "Alert", "image_url": "javascript:alert(1)"}, key, 400)
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"title": "Job", "sequence": 1, "progress_type": "percentage"}, key, 403)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = newTestServer(t, dir)
	listed := accountRequest(t, s, "GET", "/api/v1/tickers", nil, login(t, s))
	body := decode[struct {
		Tickers []struct {
			Description string `json:"description"`
		}
	}](t, listed)
	if len(body.Tickers) != 1 || body.Tickers[0].Description != "Nightly server backups" {
		t.Fatal(listed.Body.String())
	}
}
func TestContractRawProgressOrderingAndTerminalState(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	create := map[string]any{"title": "Copy", "progress_type": "raw", "raw_total": 1500, "raw_current": 0, "sequence": 1, "priority": "urgent", "message": "Copying", "image_url": "https://example.com/copy.png"}
	tick := contractCall(t, s, "PUT", "/api/v1/progress/copy", create, key, 201)
	id := tick["id"]
	p := details(t, tick, "progress")
	if p["raw_total"] != float64(1500) || p["percentage"] != float64(0) || p["status"] != "ongoing" {
		t.Fatal(p)
	}
	retry := contractCall(t, s, "PUT", "/api/v1/progress/copy", create, key, 200)
	if retry["id"] != id || retry["event_sequence"] != tick["event_sequence"] {
		t.Fatal("retry changed tick")
	}
	update := map[string]any{"sequence": 2, "raw_current": 750}
	tick = contractCall(t, s, "PUT", "/api/v1/progress/copy", update, key, 200)
	if details(t, tick, "progress")["percentage"] != float64(50) {
		t.Fatal(tick)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/copy", create, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/copy", map[string]any{"sequence": 2, "raw_current": 800}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/copy", map[string]any{"sequence": 3, "percentage": 90}, key, 400)
	contractCall(t, s, "PUT", "/api/v1/progress/copy", map[string]any{"sequence": 3, "raw_current": 1501}, key, 400)
	complete := map[string]any{"sequence": 3, "status": "completed"}
	tick = contractCall(t, s, "PUT", "/api/v1/progress/copy", complete, key, 200)
	p = details(t, tick, "progress")
	if p["status"] != "completed" || p["raw_current"] != float64(1500) {
		t.Fatal(p)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/copy", complete, key, 200)
	contractCall(t, s, "PUT", "/api/v1/progress/copy", map[string]any{"sequence": 4, "raw_current": 0}, key, 409)
	_, other := contractTicker(t, s, []string{"progress"})
	contractCall(t, s, "PUT", "/api/v1/progress/copy", create, other, 201)
}
func TestContractChildrenAndAggregation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"progress"})
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"title": "Parent", "progress_type": "raw", "raw_total": 1500, "sequence": 1, "children": []map[string]any{{"id": "a", "title": "A", "raw_total": 500}}}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/job.a", map[string]any{"sequence": 1, "raw_current": 250}, key, 200)
	parent := contractCall(t, s, "GET", "/api/v1/progress/job", nil, key, 200)
	p := details(t, parent, "progress")
	if p["raw_current"] != float64(250) {
		t.Fatal(p)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"sequence": 2, "raw_current": 500}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"sequence": 2, "status": "completed"}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/job.b", map[string]any{"title": "B", "raw_total": 1001, "sequence": 1}, key, 400)
	contractCall(t, s, "PUT", "/api/v1/progress/job.b", map[string]any{"title": "B", "raw_total": 1000, "sequence": 1}, key, 201)
	for _, child := range []string{"a", "b"} {
		contractCall(t, s, "PUT", "/api/v1/progress/job."+child, map[string]any{"sequence": 2, "status": "completed"}, key, 200)
	}
	parent = contractCall(t, s, "GET", "/api/v1/progress/job", nil, key, 200)
	if details(t, parent, "progress")["status"] != "ongoing" {
		t.Fatal(parent)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/job", map[string]any{"sequence": 2, "status": "completed"}, key, 200)
	contractCall(t, s, "PUT", "/api/v1/progress/job.a", map[string]any{"sequence": 3, "raw_current": 1}, key, 409)
	contractCall(t, s, "PUT", "/api/v1/progress/missing.child", map[string]any{"title": "Child", "raw_total": 2, "sequence": 1}, key, 404)
	contractCall(t, s, "PUT", "/api/v1/progress/job.a.nested", map[string]any{"title": "Child", "sequence": 1}, key, 400)
	contractCall(t, s, "PUT", "/api/v1/progress/percent", map[string]any{"title": "Parent", "progress_type": "percentage", "sequence": 1}, key, 201)
	contractCall(t, s, "PUT", "/api/v1/progress/percent.a", map[string]any{"title": "A", "allocation": 30, "sequence": 1, "percentage": 50}, key, 201)
	parent = contractCall(t, s, "GET", "/api/v1/progress/percent", nil, key, 200)
	if details(t, parent, "progress")["percentage"] != float64(15) {
		t.Fatal(parent)
	}
	contractCall(t, s, "PUT", "/api/v1/progress/percent.a", map[string]any{"sequence": 2, "raw_current": 1}, key, 400)
}
func TestContractDecisionDeadlineDefaultCancelAndOwnership(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s := newTestServer(t, dir)
	_, key := contractTicker(t, s, []string{"decision"})
	body := map[string]any{"request_id": "deploy", "title": "Deploy?", "priority": "high", "image_url": "https://example.com/deploy.png", "deadline_at": time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano), "options": []map[string]string{{"id": "yes", "label": "Deploy"}, {"id": "no", "label": "Abort"}}}
	tick := contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
	id := tick["id"].(string)
	d := details(t, tick, "decision")
	if d["status"] != "awaiting_decision" || d["default_option"] != nil {
		t.Fatal(d)
	}
	if tick["priority"] != "high" {
		t.Fatal(tick)
	}
	retry := contractCall(t, s, "POST", "/api/v1/decide", body, key, 200)
	if retry["id"] != id {
		t.Fatal("retry made another decision")
	}
	_, other := contractTicker(t, s, []string{"decision"})
	contractCall(t, s, "GET", "/api/v1/decisions/"+id, nil, other, 404)
	contractCall(t, s, "DELETE", "/api/v1/decisions/"+id, nil, key, 200)
	contractCall(t, s, "DELETE", "/api/v1/decisions/"+id, nil, key, 409)
	body["request_id"] = "timeout"
	body["default_option"] = "no"
	tick = contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
	id = tick["id"].(string)
	if err := s.expireDecisions(context.Background(), time.Now().Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	tick = contractCall(t, s, "GET", "/api/v1/decisions/"+id, nil, key, 200)
	d = details(t, tick, "decision")
	if d["status"] != "timed_out" || d["selected_option"] != "no" {
		t.Fatal(d)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = newTestServer(t, dir)
	tick = contractCall(t, s, "GET", "/api/v1/decisions/"+id, nil, key, 200)
	if details(t, tick, "decision")["status"] != "timed_out" {
		t.Fatal(tick)
	}
}

func TestContractUnicodeCharacterLimits(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	cookie := login(t, s)
	_, key := contractTicker(t, s, entities.TickerTypes())
	longTopic := strings.Repeat("界", 64)
	if w := accountRequest(t, s, "POST", "/api/v1/topics", map[string]any{"name": longTopic}, cookie); w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": strings.Repeat("界", 200), "message": strings.Repeat("é", 4000), "topics": []string{longTopic}}, key, 201)
	contractCall(t, s, "POST", "/api/v1/notify", map[string]any{"title": strings.Repeat("界", 201)}, key, 400)
	w := accountRequest(t, s, "POST", "/api/v1/tickers", map[string]any{"name": strings.Repeat("界", 200), "description": strings.Repeat("é", 2000)}, cookie)
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	body := decisionBody(strings.Repeat("界", 128))
	body["options"] = []map[string]string{{"id": strings.Repeat("界", 64), "label": strings.Repeat("界", 120)}, {"id": "abort", "label": "Abort"}}
	contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
}

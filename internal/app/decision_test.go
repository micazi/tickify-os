package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/server"
)

func decisionBody(id string) map[string]any {
	return map[string]any{"request_id": id, "title": "Deploy?", "deadline_at": stamp(time.Now().Add(time.Minute)), "options": []map[string]string{{"id": "deploy", "label": "Deploy"}, {"id": "abort", "label": "Abort"}}}
}
func TestDecisionAtomicResponseAndCancellation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	created := contractCall(t, s, "POST", "/api/v1/decide", decisionBody("race"), key, 201)
	id := created["id"].(string)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, status := range []string{"chosen", "cancelled"} {
		group.Add(1)
		go func(status string) {
			defer group.Done()
			var e error
			if status == "chosen" {
				_, e = s.useCases.Decisions.Respond(context.Background(), id, "deploy", "admin")
			} else {
				_, e = s.useCases.Decisions.Cancel(context.Background(), key, id)
			}
			results <- e
		}(status)
	}
	group.Wait()
	close(results)
	wins := 0
	for e := range results {
		if e == nil {
			wins++
		}
	}
	if wins != 1 {
		t.Fatalf("resolution winners: %d", wins)
	}
	tick, e := s.useCases.Decisions.Get(context.Background(), key, id)
	if e != nil {
		t.Fatal(e)
	}
	if len(tick.Decision.Audit) != 2 {
		t.Fatalf("audit: %+v", tick.Decision.Audit)
	}
}
func TestDecisionDeadlineBoundaryAndLateCancellation(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	body := decisionBody("deadline")
	body["default_option"] = "abort"
	created := contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
	id := created["id"].(string)
	deadline, _ := time.Parse(time.RFC3339Nano, details(t, created, "decision")["deadline_at"].(string))
	tick, e := s.useCasesAt(deadline).Decisions.Respond(context.Background(), id, "deploy", "admin")
	if e == nil || tick.Decision.Status != "timed_out" || tick.Decision.SelectedOption == nil || *tick.Decision.SelectedOption != "abort" {
		t.Fatalf("late answer: %+v %v", tick, e)
	}
}
func TestDecisionAwaitDisconnectPersistsCancellationAndFallback(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	for _, fallback := range []bool{false, true} {
		body := decisionBody("disconnect-no-default")
		delete(body, "deadline_at")
		body["timeout_seconds"] = 120
		if fallback {
			body["request_id"] = "disconnect-default"
			body["default_option"] = "abort"
		}
		r := entities.DecisionInput{RequestID: body["request_id"].(string), Title: "Deploy?", Options: []entities.DecisionOption{{ID: "deploy", Label: "Deploy"}, {ID: "abort", Label: "Abort"}}, TimeoutSeconds: ptr(int64(120))}
		if fallback {
			r.DefaultOption = ptr("abort")
		}
		tick, _, e := s.useCases.Decisions.Create(context.Background(), key, r, true)
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, e = s.useCases.Decisions.Wait(ctx, tick.ID, tick.TickerID); e == nil {
			t.Fatal("await should return cancellation")
		}
		tick, e = s.useCases.Decisions.Get(context.Background(), key, tick.ID)
		if e != nil {
			t.Fatal(e)
		}
		d := tick.Decision
		if d.Status != "cancelled" || d.ResolutionReason == nil || *d.ResolutionReason != "client_disconnected" {
			t.Fatalf("disconnect: %+v", d)
		}
		if fallback && (d.SelectedOption == nil || *d.SelectedOption != "abort") || !fallback && d.SelectedOption != nil {
			t.Fatalf("fallback: %+v", d)
		}
	}
}
func TestDecisionResponseFeedAndDefaultFreeExpiry(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	cookie := login(t, s)
	created := contractCall(t, s, "POST", "/api/v1/decide", decisionBody("answer"), key, 201)
	id := created["id"].(string)
	w := accountRequest(t, s, http.MethodPost, "/api/v1/decisions/"+id+"/respond", map[string]string{"option_id": "deploy"}, cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	tick := decode[Tick](t, w)
	if tick.Decision.Status != "chosen" || *tick.Decision.SelectedOption != "deploy" {
		t.Fatal(tick)
	}
	feed := decode[server.FeedPageResponse](t, accountRequest(t, s, "GET", "/api/v1/feed", nil, cookie))
	if len(feed.Decisions) != 0 || len(feed.Items) != 1 || feed.Items[0].Decision.Status != "chosen" {
		t.Fatal(feed)
	}
	created = contractCall(t, s, "POST", "/api/v1/decide", decisionBody("expire-no-default"), key, 201)
	if e := s.expireDecisions(context.Background(), time.Now().Add(2*time.Minute)); e != nil {
		t.Fatal(e)
	}
	tick = decode[Tick](t, request(t, s, "GET", "/api/v1/decisions/"+created["id"].(string), nil, nil, key))
	if tick.Decision.Status != "timed_out" || tick.Decision.SelectedOption != nil {
		t.Fatal(tick)
	}
}

func TestDecisionAwaitEndpointWaitsThenUnblocksOrCancels(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		t.Run(fmt.Sprint("disconnect=", disconnect), func(t *testing.T) {
			s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
			tickerID, key := contractTicker(t, s, []string{"decision"})
			body := decisionBody("await-endpoint")
			delete(body, "deadline_at")
			body["timeout_seconds"] = 120
			body["default_option"] = "abort"
			raw, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := httptest.NewRequest("POST", "/api/v1/decide?await=true", bytes.NewReader(raw)).WithContext(ctx)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+key)
			w := httptest.NewRecorder()
			done := make(chan struct{})
			go func() { defer close(done); s.Handler().ServeHTTP(w, r) }()
			var id string
			limit := time.NewTimer(3 * time.Second)
			defer limit.Stop()
			poll := time.NewTicker(5 * time.Millisecond)
			defer poll.Stop()
		waitForSave:
			for {
				select {
				case <-limit.C:
					t.Fatal("await did not persist promptly")
				case <-poll.C:
					e = s.store.DB().QueryRow(`SELECT tick_id FROM decisions WHERE ticker_id=? AND request_id=?`, tickerID, "await-endpoint").Scan(&id)
					if e == nil {
						break waitForSave
					}
				case <-done:
					t.Fatalf("await returned before resolution: %d %s", w.Code, w.Body.String())
				}
			}
			if disconnect {
				cancel()
			} else {
				answer := accountRequest(t, s, "POST", "/api/v1/decisions/"+id+"/respond", map[string]string{"option_id": "deploy"}, login(t, s))
				if answer.Code != 200 {
					t.Fatal(answer.Code, answer.Body.String())
				}
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("await did not unblock")
			}
			tick, e := s.useCases.Decisions.Get(context.Background(), key, id)
			if e != nil {
				t.Fatal(e)
			}
			if disconnect {
				if tick.Decision.Status != "cancelled" || *tick.Decision.SelectedOption != "abort" {
					t.Fatal(tick)
				}
			} else {
				if w.Code != 201 || tick.Decision.Status != "chosen" {
					t.Fatal(w.Code, w.Body.String(), tick)
				}
			}
		})
	}
}

func TestDecisionValidationAndExplicitCancelNeverSelectsDefault(t *testing.T) {
	s := newTestServer(t, filepath.Join(t.TempDir(), "data"))
	_, key := contractTicker(t, s, []string{"decision"})
	for _, change := range []func(map[string]any){
		func(b map[string]any) { delete(b, "deadline_at") }, func(b map[string]any) { b["timeout_seconds"] = 5 }, func(b map[string]any) { b["default_option"] = "missing" }, func(b map[string]any) { b["deadline_at"] = stamp(time.Now().Add(-time.Hour)) }, func(b map[string]any) {
			b["options"] = []map[string]string{{"id": "same", "label": "One"}, {"id": "same", "label": "Two"}}
		},
	} {
		body := decisionBody("invalid")
		change(body)
		contractCall(t, s, "POST", "/api/v1/decide", body, key, 400)
	}
	body := decisionBody("cancel-default")
	body["default_option"] = "abort"
	created := contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
	cancelled := contractCall(t, s, "DELETE", "/api/v1/decisions/"+created["id"].(string), nil, key, 200)
	if details(t, cancelled, "decision")["selected_option"] != nil {
		t.Fatal(cancelled)
	}
}

package app

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
	"github.com/micazi/tickify-os/internal/server"
)

func TestTickerAuthorizationAcrossNotificationAndProgress(t *testing.T) {
	s := newTestServer(t, t.TempDir())
	_, owner := contractTicker(t, s, []string{"notification", "progress"})
	_, other := contractTicker(t, s, []string{"progress"})
	_, forbidden := contractTicker(t, s, []string{"decision"})
	revokedID, revoked := contractTicker(t, s, []string{"notification", "progress"})
	if w := accountRequest(t, s, "DELETE", "/api/v1/tickers/"+revokedID, nil, login(t, s)); w.Code != 204 {
		t.Fatalf("revoke returned %d: %s", w.Code, w.Body)
	}
	progressPath := "/api/v1/progress/build"
	progress := map[string]any{"title": "Build", "progress_type": "percentage", "sequence": 1, "percentage": 10}
	created := contractCall(t, s, "PUT", progressPath, progress, owner, 201)
	readBack := contractCall(t, s, "GET", progressPath, nil, owner, 200)
	if readBack["id"] != created["id"] {
		t.Fatalf("owner GET returned a different Progress Tick: %+v", readBack)
	}
	updates, unsub := s.hub.Subscribe()
	defer unsub()
	for _, tc := range []struct {
		name string
		key  string
		code int
	}{
		{"missing", "", 401},
		{"invalid", "invalid-test-key", 401},
		{"revoked", revoked, 401},
		{"forbidden", forbidden, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contractCall(t, s, "POST", "/api/v1/notify", map[string]string{"title": "Denied"}, tc.key, tc.code)
			contractCall(t, s, "PUT", progressPath, progress, tc.key, tc.code)
			contractCall(t, s, "GET", progressPath, nil, tc.key, tc.code)
		})
	}
	contractCall(t, s, "GET", progressPath, nil, other, 404)
	contractCall(t, s, "PUT", progressPath, map[string]any{"sequence": 1, "percentage": 20}, owner, 409)
	select {
	case event := <-updates:
		t.Fatalf("denied or failed operation published: %+v", event)
	default:
	}
}

func decisionTestInput(now time.Time) entities.DecisionInput {
	return entities.DecisionInput{
		RequestID: "d1", Title: "Deploy?", DeadlineAt: ptr(stamp(now.Add(time.Minute))),
		Options: []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
	}
}

func readStoredDecision(t *testing.T, s *Server, id, owner string) (tick entities.Tick, events int) {
	t.Helper()
	ctx := context.Background()
	if err := s.store.Read(ctx, func(tx ports.ReadTx) error {
		var err error
		tick, err = tx.Decisions().FindByID(ctx, id, owner)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.DB().QueryRow("SELECT count(*) FROM tick_events WHERE tick_id=?", id).Scan(&events); err != nil {
		t.Fatal(err)
	}
	return tick, events
}

func installDecisionClock(t *testing.T, s *Server, now *time.Time) {
	t.Helper()
	s.watchdogCancel()
	<-s.watchdogDone
	bundle := usecases.New(s.store, usecases.WithClock(func() time.Time { return *now }),
		usecases.WithEventPublisher(s.hub), usecases.WithDecisionWaiter(s.hub.DecisionWaiter()))
	handler, err := s.srv.Bind(server.Runtime{UseCases: bundle, Hub: s.hub})
	if err != nil {
		t.Fatal(err)
	}
	s.handler.Store(&handler)
}

func TestDecisionDeleteHonorsOwnershipBeforeDeadlineResolution(t *testing.T) {
	for _, tc := range []struct {
		name     string
		elapsed  time.Duration
		code     int
		status   entities.DecisionStatus
		actor    string
		reason   string
		selected *string
	}{
		{"before deadline", time.Minute - time.Nanosecond, 200, entities.DecisionCancelled, "ticker", "explicit_cancellation", nil},
		{"at deadline", time.Minute, 409, entities.DecisionTimedOut, "system", "deadline_reached", ptr("no")},
		{"after deadline", time.Minute + time.Nanosecond, 409, entities.DecisionTimedOut, "system", "deadline_reached", ptr("no")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, t.TempDir())
			ownerID, owner := contractTicker(t, s, []string{"decision"})
			_, other := contractTicker(t, s, []string{"decision"})
			now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
			installDecisionClock(t, s, &now)
			body := decisionBody("delete")
			body["deadline_at"] = stamp(now.Add(time.Minute))
			body["default_option"] = "no"
			body["options"] = []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}}
			id := contractCall(t, s, "POST", "/api/v1/decide", body, owner, 201)["id"].(string)
			path := "/api/v1/decisions/" + id
			original, beforeEvents := readStoredDecision(t, s, id, ownerID)
			if original.Decision.Status != entities.DecisionAwaiting || len(original.Decision.Audit) != 1 || beforeEvents != 1 {
				t.Fatalf("invalid fixture: %+v events=%d", original.Decision, beforeEvents)
			}
			updates, unsub := s.hub.Subscribe()
			defer unsub()
			wake, unsubscribe := s.hub.SubscribeDecision(id)
			defer unsubscribe()
			now = now.Add(tc.elapsed)

			contractCall(t, s, "DELETE", path, nil, other, 404)
			afterDenied, deniedEvents := readStoredDecision(t, s, id, ownerID)
			if !reflect.DeepEqual(afterDenied, original) || deniedEvents != beforeEvents {
				t.Fatalf("denied DELETE changed persisted Decision: %+v events=%d", afterDenied.Decision, deniedEvents)
			}
			select {
			case event := <-updates:
				t.Fatalf("denied DELETE published: %+v", event)
			case <-wake:
				t.Fatal("denied DELETE woke a waiter")
			default:
			}

			contractCall(t, s, "DELETE", path, nil, owner, tc.code)
			resolved, resolvedEvents := readStoredDecision(t, s, id, ownerID)
			assertStoredDecisionResolution(t, original, resolved, tc.status, tc.actor, tc.reason, tc.selected, now, resolvedEvents)
			select {
			case event := <-updates:
				if event.Refresh || !reflect.DeepEqual(event.Tick, resolved) {
					t.Fatalf("published snapshot differs from SQLite: %+v", event)
				}
			default:
				t.Fatal("missing publication")
			}
			select {
			case <-wake:
			default:
				t.Fatal("missing waiter notification")
			}
			contractCall(t, s, "DELETE", path, nil, owner, 409)
			afterRetry, retryEvents := readStoredDecision(t, s, id, ownerID)
			if !reflect.DeepEqual(afterRetry, resolved) || retryEvents != resolvedEvents {
				t.Fatal("terminal retry changed durable state")
			}
			select {
			case event := <-updates:
				t.Fatalf("terminal retry or original resolution published twice: %+v", event)
			case <-wake:
				t.Fatal("terminal retry woke a waiter")
			default:
			}
		})
	}
}

func assertStoredDecisionResolution(t *testing.T, original, resolved entities.Tick, status entities.DecisionStatus, actor, reason string, selected *string, now time.Time, events int) {
	t.Helper()
	d := resolved.Decision
	at := stamp(now)
	wantAudit := []entities.DecisionAuditEvent{
		original.Decision.Audit[0],
		{Event: string(status), Actor: actor, OptionID: selected, At: at},
	}
	if d.Status != status || !reflect.DeepEqual(d.SelectedOption, selected) ||
		!reflect.DeepEqual(d.ResolvedBy, &actor) || !reflect.DeepEqual(d.ResolutionReason, &reason) ||
		!reflect.DeepEqual(d.ResolvedAt, &at) || !reflect.DeepEqual(d.Audit, wantAudit) ||
		resolved.UpdatedAt != at || resolved.EventSequence != original.EventSequence+1 || events != 2 {
		t.Fatalf("resolution=%+v updated_at=%s sequence=%d events=%d", d, resolved.UpdatedAt, resolved.EventSequence, events)
	}
}

func TestDecisionCanonicalDigestAndHTTPReplay(t *testing.T) {
	s := newTestServer(t, t.TempDir())
	for _, tc := range []struct {
		name   string
		digest string
	}{
		{"omitted", "d2c3d3a1968f9c483a20427cca9d01a364e88516fec6645fb547ca8acea747b1"},
		{"explicit normal", "e1e8bc9eca77a79f3f5a5b15072b848e6c7a92bbd84581bcdbae3d7e7d96d2e9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each owner can use the same request ID with its own canonical payload.
			_, key, err := s.useCases.Tickers.Create(context.Background(), tc.name, "", []entities.TickType{entities.TickDecision})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
			installDecisionClock(t, s, &now)
			body := map[string]any{"request_id": "d1", "title": "Deploy?", "deadline_at": stamp(now.Add(time.Minute)),
				"options": []map[string]string{{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}}}
			if tc.name == "explicit normal" {
				body["priority"] = "normal"
			}
			created := contractCall(t, s, "POST", "/api/v1/decide", body, key, 201)
			id := created["id"]
			var digest string
			if err := s.store.DB().QueryRow("SELECT request_hash FROM decisions WHERE tick_id=?", id).Scan(&digest); err != nil || digest != tc.digest {
				t.Fatalf("canonical digest=%q, want %q: %v", digest, tc.digest, err)
			}
			now = now.Add(time.Second)
			replay := contractCall(t, s, "POST", "/api/v1/decide", body, key, 200)
			if replay["id"] != id || replay["event_sequence"] != created["event_sequence"] || replay["priority"] != "normal" ||
				details(t, replay, "decision")["deadline_at"] != body["deadline_at"] {
				t.Fatalf("replay changed ID, deadline, priority or sequence: %+v", replay)
			}
			body["title"] = "Different content"
			contractCall(t, s, "POST", "/api/v1/decide", body, key, 409)
			body["title"] = "Deploy?"
			if tc.name == "omitted" {
				body["priority"] = "normal"
			} else {
				delete(body, "priority")
			}
			contractCall(t, s, "POST", "/api/v1/decide", body, key, 409)
		})
	}
}

type observedDecisionWrite struct {
	ports.TransactionRunner
	callbackCompleted bool
}

func (r *observedDecisionWrite) Write(ctx context.Context, fn func(ports.WriteTx) error) error {
	return r.TransactionRunner.Write(ctx, func(tx ports.WriteTx) error {
		err := fn(tx)
		r.callbackCompleted = err == nil
		return err
	})
}

func TestDecisionResolutionRollbackAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		trigger    string
		errorText  string
		commitFail bool
	}{
		{"event insert failure", "SELECT RAISE(ABORT, 'test decision event rejected');", "test decision event rejected", false},
		{"deferred foreign key failure", "INSERT INTO decision_test_commit(tick_id) VALUES ('missing');", "FOREIGN KEY constraint failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t, t.TempDir())
			owner, key := contractTicker(t, s, []string{"decision"})
			ctx := context.Background()
			now := time.Now().UTC()
			created, _, err := s.useCasesAt(now).Decisions.Create(ctx, key, decisionTestInput(now), false)
			if err != nil {
				t.Fatal(err)
			}
			original, beforeEvents := readStoredDecision(t, s, created.ID, owner)
			if original.Decision.Status != entities.DecisionAwaiting || len(original.Decision.Audit) != 1 || beforeEvents != 1 {
				t.Fatalf("invalid fixture: %+v events=%d", original.Decision, beforeEvents)
			}
			if _, err := s.store.DB().Exec(`CREATE TABLE decision_test_commit (
				tick_id TEXT REFERENCES ticks(id) DEFERRABLE INITIALLY DEFERRED
			)`); err != nil {
				t.Fatal(err)
			}
			// Scope the fault to subsequent events for this existing Decision.
			trigger := fmt.Sprintf(`CREATE TRIGGER decision_resolution_test_failure AFTER INSERT ON tick_events
				WHEN NEW.tick_id = '%s' BEGIN %s END`, created.ID, tc.trigger)
			if _, err := s.store.DB().Exec(trigger); err != nil {
				t.Fatal(err)
			}
			updates, unsub := s.hub.Subscribe()
			defer unsub()
			wake, unsubscribe := s.hub.SubscribeDecision(created.ID)
			defer unsubscribe()
			runner := &observedDecisionWrite{TransactionRunner: s.store}
			now = now.Add(time.Second)
			uc := usecases.New(runner, usecases.WithClock(func() time.Time { return now }),
				usecases.WithEventPublisher(s.hub), usecases.WithDecisionWaiter(s.hub.DecisionWaiter()))
			if _, err := uc.Decisions.Respond(ctx, created.ID, "yes", "admin"); err == nil ||
				!strings.Contains(err.Error(), tc.errorText) || runner.callbackCompleted != tc.commitFail {
				t.Fatalf("expected %q with callback completed=%t, got err=%v completed=%t", tc.errorText, tc.commitFail, err, runner.callbackCompleted)
			}
			rolledBack, failedEvents := readStoredDecision(t, s, created.ID, owner)
			if !reflect.DeepEqual(rolledBack, original) || failedEvents != beforeEvents {
				t.Fatalf("resolution failure changed durable state: %+v events=%d", rolledBack.Decision, failedEvents)
			}
			select {
			case event := <-updates:
				t.Fatalf("uncommitted resolution published: %+v", event)
			case <-wake:
				t.Fatal("uncommitted resolution woke a waiter")
			default:
			}
			if _, err := s.store.DB().Exec("DROP TRIGGER decision_resolution_test_failure"); err != nil {
				t.Fatal(err)
			}
			committed, err := uc.Decisions.Respond(ctx, created.ID, "yes", "admin")
			if err != nil {
				t.Fatal(err)
			}
			readBack, events := readStoredDecision(t, s, created.ID, owner)
			assertStoredDecisionResolution(t, original, readBack, entities.DecisionChosen, "admin", "human_choice", ptr("yes"), now, events)
			if !reflect.DeepEqual(readBack, committed) {
				t.Fatalf("returned Decision differs from SQLite: %+v", committed)
			}
			select {
			case event := <-updates:
				if event.Refresh || !reflect.DeepEqual(event.Tick, readBack) {
					t.Fatalf("wrong committed event: %+v", event)
				}
			default:
				t.Fatal("missing committed event")
			}
			select {
			case extra := <-updates:
				t.Fatalf("extra committed event: %+v", extra)
			default:
			}
			select {
			case <-wake:
			default:
				t.Fatal("missing committed wakeup")
			}
		})
	}
}

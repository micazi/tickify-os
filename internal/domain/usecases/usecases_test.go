package usecases_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

type fakePublisher struct {
	events []entities.Tick
}

func (p *fakePublisher) Publish(tick entities.Tick) {
	p.events = append(p.events, tick)
}

type fakeTxRunner struct {
	beginErr      error
	lookupErr     error
	notifyErr     error
	lookups       int
	resolveEvents []entities.DecisionAuditEvent
	tickers       map[string]entities.Ticker
	digests       map[string]string
	topics        map[string]entities.Topic
	ticks         map[string]entities.Tick
	hashes        map[string]string
	seq           int64
}

func newFakeTxRunner() *fakeTxRunner {
	return &fakeTxRunner{
		tickers: make(map[string]entities.Ticker),
		digests: make(map[string]string),
		topics:  make(map[string]entities.Topic),
		ticks:   make(map[string]entities.Tick),
		hashes:  make(map[string]string),
	}
}

func (r *fakeTxRunner) Write(_ context.Context, fn func(ports.WriteTx) error) error {
	if r.beginErr != nil {
		return r.beginErr
	}
	return fn(testTxScope{r})
}

func (r *fakeTxRunner) Read(_ context.Context, fn func(ports.ReadTx) error) error {
	if r.beginErr != nil {
		return r.beginErr
	}
	return fn(testTxScope{r})
}

type testTxScope struct{ *fakeTxRunner }

func (s testTxScope) Tickers() ports.TickerRepository {
	return tickerRepoAdapter{s.fakeTxRunner}
}
func (s testTxScope) Topics() ports.TopicRepository {
	return topicRepoAdapter{s.fakeTxRunner}
}
func (s testTxScope) Notifications() ports.NotificationRepository {
	return notifRepoAdapter{s.fakeTxRunner}
}
func (s testTxScope) Progress() ports.ProgressRepository {
	return progressRepoAdapter{s.fakeTxRunner}
}
func (s testTxScope) Decisions() ports.DecisionRepository {
	return decisionRepoAdapter{s.fakeTxRunner}
}
func (testTxScope) HistoryWriter() ports.HistoryWriter { return nil }

type visibleHistoryRepo struct{ ports.FeedRepository }

func (visibleHistoryRepo) HistoryHidden(context.Context, string) (bool, error) { return false, nil }

func (s testTxScope) Feed() ports.FeedRepository             { return visibleHistoryRepo{} }
func (s testTxScope) Admin() ports.AdminRepository           { return nil }
func (s testTxScope) Appearance() ports.AppearanceRepository { return nil }
func (s testTxScope) Devices() ports.DeviceRepository        { return nil }
func (s testTxScope) Push() ports.PushRepository             { return nil }

type tickerRepoAdapter struct{ *fakeTxRunner }

func (a tickerRepoAdapter) Insert(_ context.Context, ticker entities.Ticker, digest string) (entities.Ticker, error) {
	ticker.ID = "ticker-1"
	a.tickers[ticker.ID] = ticker
	a.digests[digest] = ticker.ID
	return ticker, nil
}
func (a tickerRepoAdapter) FindByKeyDigest(_ context.Context, digest string) (entities.Ticker, error) {
	a.lookups++
	if a.lookupErr != nil {
		return entities.Ticker{}, a.lookupErr
	}
	id, ok := a.digests[digest]
	if !ok {
		return entities.Ticker{}, entities.ErrInvalidTickerKey
	}
	return a.tickers[id], nil
}
func (a tickerRepoAdapter) FindByID(_ context.Context, id string) (entities.Ticker, error) {
	t, ok := a.tickers[id]
	if !ok {
		return entities.Ticker{}, entities.ErrNotFound
	}
	return t, nil
}
func (a tickerRepoAdapter) List(_ context.Context) ([]entities.Ticker, error) {
	var out []entities.Ticker
	for _, t := range a.tickers {
		out = append(out, t)
	}
	return out, nil
}
func (a tickerRepoAdapter) UpdateTopics(_ context.Context, id string, restricted bool, allowedTopics []string) (entities.Ticker, error) {
	t, ok := a.tickers[id]
	if !ok {
		return entities.Ticker{}, entities.ErrNotFound
	}
	t.TopicsRestricted = restricted
	t.AllowedTopics = slices.Clone(allowedTopics)
	a.tickers[id] = t
	return t, nil
}
func (a tickerRepoAdapter) Revoke(_ context.Context, id string, now time.Time) (bool, error) {
	t, ok := a.tickers[id]
	if !ok || t.RevokedAt != "" {
		return false, nil
	}
	t.RevokedAt = now.UTC().Format(time.RFC3339Nano)
	a.tickers[id] = t
	return true, nil
}

type topicRepoAdapter struct{ *fakeTxRunner }

func (a topicRepoAdapter) Insert(_ context.Context, topic entities.Topic) (entities.Topic, error) {
	lower := strings.ToLower(topic.Name)
	if _, exists := a.topics[lower]; exists {
		return entities.Topic{}, entities.Conflict("topic already exists")
	}
	a.topics[lower] = topic
	return topic, nil
}
func (a topicRepoAdapter) List(_ context.Context) ([]entities.Topic, error) {
	out := make([]entities.Topic, 0, len(a.topics))
	for _, topic := range a.topics {
		out = append(out, topic)
	}
	return out, nil
}
func (a topicRepoAdapter) Delete(_ context.Context, name string) (bool, error) {
	lower := strings.ToLower(name)
	if _, ok := a.topics[lower]; !ok {
		return false, nil
	}
	delete(a.topics, lower)
	for id, tk := range a.tickers {
		filtered := make([]string, 0, len(tk.AllowedTopics))
		for _, allowed := range tk.AllowedTopics {
			if strings.ToLower(allowed) != lower {
				filtered = append(filtered, allowed)
			}
		}
		tk.AllowedTopics = filtered
		a.tickers[id] = tk
	}
	return true, nil
}
func (a topicRepoAdapter) FindByNames(_ context.Context, names []string) ([]entities.Topic, error) {
	out := make([]entities.Topic, 0, len(names))
	for _, name := range names {
		if topic, ok := a.topics[strings.ToLower(name)]; ok {
			out = append(out, topic)
		}
	}
	return out, nil
}

type notifRepoAdapter struct{ *fakeTxRunner }

func (a notifRepoAdapter) Insert(_ context.Context, n entities.Tick, now time.Time) (entities.Tick, error) {
	a.seq++
	if a.notifyErr != nil {
		return entities.Tick{}, a.notifyErr
	}
	n.ID = "notif-1"
	n.EventSequence = a.seq
	n.CreatedAt = now.UTC().Format(time.RFC3339Nano)
	n.UpdatedAt = n.CreatedAt
	return n, nil
}

type progressRepoAdapter struct{ *fakeTxRunner }

func (a progressRepoAdapter) FindByExternalID(_ context.Context, tickerID, externalID string) (entities.Tick, string, error) {
	for _, t := range a.ticks {
		if t.TickerID == tickerID && t.Progress != nil && t.Progress.ExternalID == externalID {
			return a.withChildren(t), a.hashes[t.ID], nil
		}
	}
	return entities.Tick{}, "", entities.ErrNotFound
}
func (a progressRepoAdapter) FindByID(_ context.Context, id string, withChildren bool) (entities.Tick, string, error) {
	t, ok := a.ticks[id]
	if !ok {
		return entities.Tick{}, "", entities.ErrNotFound
	}
	if withChildren {
		return a.withChildren(t), a.hashes[t.ID], nil
	}
	return t, a.hashes[t.ID], nil
}
func (a progressRepoAdapter) withChildren(t entities.Tick) entities.Tick {
	if t.Progress == nil {
		return t
	}
	cp := *t.Progress
	cp.Children = nil
	for _, cand := range a.ticks {
		if cand.Progress != nil && cand.Progress.ParentID != nil && *cand.Progress.ParentID == t.ID {
			cp.Children = append(cp.Children, cand)
		}
	}
	t.Progress = &cp
	return t
}
func (a progressRepoAdapter) Insert(_ context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	a.seq++
	tick.ID = "prog-" + tick.Progress.ExternalID
	tick.EventSequence = a.seq
	tick.CreatedAt = now.UTC().Format(time.RFC3339Nano)
	tick.UpdatedAt = tick.CreatedAt
	a.ticks[tick.ID] = tick
	a.hashes[tick.ID] = requestHash
	return tick, nil
}
func (a progressRepoAdapter) Update(_ context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	a.seq++
	tick.EventSequence = a.seq
	tick.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	a.ticks[tick.ID] = tick
	a.hashes[tick.ID] = requestHash
	return tick, nil
}
func (a progressRepoAdapter) Acknowledge(_ context.Context, id string, _ time.Time) error {
	t := a.ticks[id]
	cp := *t.Progress
	cp.Acknowledged = true
	t.Progress = &cp
	a.ticks[id] = t
	return nil
}
func (a progressRepoAdapter) ListOngoingIDs(_ context.Context) ([]string, error) {
	var ids []string
	for id, t := range a.ticks {
		if t.Progress != nil && t.Progress.Status == "ongoing" && t.Progress.InactivityTimeoutSeconds > 0 {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
func (a progressRepoAdapter) RecordEvent(_ context.Context, tick entities.Tick, now time.Time) (entities.Tick, error) {
	a.seq++
	tick.EventSequence = a.seq
	tick.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	a.ticks[tick.ID] = tick
	return tick, nil
}

type decisionRepoAdapter struct{ *fakeTxRunner }

func (a decisionRepoAdapter) FindByRequestID(_ context.Context, tickerID, requestID string) (string, string, error) {
	for _, t := range a.ticks {
		if t.TickerID == tickerID && t.Decision != nil && t.Decision.RequestID == requestID {
			return t.ID, a.hashes[t.ID], nil
		}
	}
	return "", "", entities.ErrNotFound
}
func (a decisionRepoAdapter) FindByID(_ context.Context, id, owner string) (entities.Tick, error) {
	t, ok := a.ticks[id]
	if !ok || t.Decision == nil || (owner != "" && t.TickerID != owner) {
		return entities.Tick{}, entities.ErrNotFound
	}
	cp := *t.Decision
	cp.Audit = slices.Clone(t.Decision.Audit)
	t.Decision = &cp
	return t, nil
}
func (a decisionRepoAdapter) Insert(_ context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error) {
	a.seq++
	tick.ID = "dec-1"
	tick.EventSequence = a.seq
	tick.CreatedAt = now.UTC().Format(time.RFC3339Nano)
	tick.UpdatedAt = tick.CreatedAt
	tick.Decision.Audit = append(tick.Decision.Audit, entities.DecisionAuditEvent{Event: "created", Actor: "ticker", At: tick.CreatedAt})
	a.ticks[tick.ID] = tick
	a.hashes[tick.ID] = requestHash
	return tick, nil
}
func (a decisionRepoAdapter) Resolve(_ context.Context, tick entities.Tick, event entities.DecisionAuditEvent, now time.Time) (entities.Tick, error) {
	cur := a.ticks[tick.ID]
	if cur.Decision.Status != "awaiting_decision" {
		return entities.Tick{}, entities.ErrConflict
	}
	a.resolveEvents = append(a.resolveEvents, event)
	a.seq++
	cp := *tick.Decision
	cp.Audit = slices.Clone(tick.Decision.Audit)
	cur.Decision = &cp
	cur.EventSequence = a.seq
	cur.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	a.ticks[tick.ID] = cur
	return cur, nil
}
func (a decisionRepoAdapter) ListAwaitingDeadlines(_ context.Context) ([]ports.AwaitingDecision, error) {
	var out []ports.AwaitingDecision
	for _, t := range a.ticks {
		if t.Decision != nil && t.Decision.Status == "awaiting_decision" {
			out = append(out, ports.AwaitingDecision{ID: t.ID, DeadlineAt: t.Decision.DeadlineAt})
		}
	}
	return out, nil
}

func TestNotificationBeginTxErrorMapsToErrKeyLookup(t *testing.T) {
	txRunner := newFakeTxRunner()
	txRunner.beginErr = errors.New("db closed")
	b := usecases.New(txRunner)
	if _, err := b.Notifications.Create(context.Background(), "key", entities.Content{Title: "Hi"}); !errors.Is(err, entities.ErrKeyLookup) {
		t.Fatalf("expected ErrKeyLookup, got %v", err)
	}
}

func TestProgressReplayAndRepeatAckDoNotPublish(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	txRunner := newFakeTxRunner()
	pub := &fakePublisher{}
	b := usecases.New(txRunner, usecases.WithClock(func() time.Time { return now }), usecases.WithEventPublisher(pub))

	_, key, err := b.Tickers.Create(context.Background(), "Build", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	title := "Job"
	pct := 10.0
	req := entities.ProgressInput{Title: &title, ProgressType: "percentage", Sequence: 1, Percentage: &pct}
	tick, created, err := b.Progress.Upsert(context.Background(), key, "job", req)
	if err != nil || !created || len(pub.events) != 1 {
		t.Fatalf("create failed: created=%t events=%d err=%v", created, len(pub.events), err)
	}
	replay, created, err := b.Progress.Upsert(context.Background(), key, "job", req)
	if err != nil || created || replay.ID != tick.ID || len(pub.events) != 1 {
		t.Fatalf("replay should not publish: created=%t events=%d err=%v", created, len(pub.events), err)
	}
	if _, _, err := b.Progress.Upsert(context.Background(), key, "job", entities.ProgressInput{Sequence: 2, Status: "failed"}); err != nil {
		t.Fatal(err)
	}
	if len(pub.events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(pub.events))
	}
	if _, err := b.Progress.Acknowledge(context.Background(), tick.ID); err != nil || len(pub.events) != 3 {
		t.Fatalf("first ack: events=%d err=%v", len(pub.events), err)
	}
	if _, err := b.Progress.Acknowledge(context.Background(), tick.ID); err != nil || len(pub.events) != 3 {
		t.Fatalf("repeat ack should not publish: events=%d err=%v", len(pub.events), err)
	}
}

func TestDecisionLateResponseCommitsPublishesAndReturnsConflict(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	txRunner := newFakeTxRunner()
	pub := &fakePublisher{}
	b := usecases.New(txRunner, usecases.WithClock(func() time.Time { return now }), usecases.WithEventPublisher(pub))

	_, key, err := b.Tickers.Create(context.Background(), "Deploy", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := now.Add(time.Minute).Format(time.RFC3339Nano)
	fallback := "no"
	tick, _, err := b.Decisions.Create(context.Background(), key, entities.DecisionInput{
		RequestID:     "d1",
		Title:         "Deploy?",
		DeadlineAt:    &deadline,
		DefaultOption: &fallback,
		Options:       []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
	}, false)
	if err != nil || len(pub.events) != 1 {
		t.Fatalf("create failed: events=%d err=%v", len(pub.events), err)
	}

	now = now.Add(2 * time.Minute)
	resolved, err := b.Decisions.Respond(context.Background(), tick.ID, "yes", "admin")
	if !errors.Is(err, entities.ErrConflict) || resolved.Decision.Status != "timed_out" || len(pub.events) != 2 {
		t.Fatalf("late respond got status=%s events=%d err=%v", resolved.Decision.Status, len(pub.events), err)
	}
	if _, err := b.Decisions.Respond(context.Background(), tick.ID, "yes", "admin"); !errors.Is(err, entities.ErrConflict) || len(pub.events) != 2 {
		t.Fatalf("already-terminal respond should not publish: events=%d err=%v", len(pub.events), err)
	}
}

func TestDecisionWaitReturnsErrServerShuttingDownWithoutCancelling(t *testing.T) {
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	txRunner := newFakeTxRunner()
	pub := &fakePublisher{}
	shutdownCh := make(chan struct{})
	b := usecases.New(txRunner, usecases.WithClock(func() time.Time { return now }), usecases.WithEventPublisher(pub), usecases.WithShutdownChannel(shutdownCh))

	_, key, _ := b.Tickers.Create(context.Background(), "Deploy", "", nil)
	timeout := int64(60)
	fallback := "no"
	tick, _, err := b.Decisions.Create(context.Background(), key, entities.DecisionInput{
		RequestID:      "d-wait",
		Title:          "Deploy?",
		TimeoutSeconds: &timeout,
		DefaultOption:  &fallback,
		Options:        []entities.DecisionOption{{ID: "yes", Label: "Yes"}, {ID: "no", Label: "No"}},
	}, true)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	close(shutdownCh)
	cancel()
	if _, err := b.Decisions.Wait(ctx, tick.ID, tick.TickerID); !errors.Is(err, entities.ErrServerShuttingDown) {
		t.Fatalf("expected ErrServerShuttingDown, got %v", err)
	}
	loaded, err := b.Decisions.Get(context.Background(), key, tick.ID)
	if err != nil || loaded.Decision.Status != "awaiting_decision" {
		t.Fatalf("decision should remain awaiting_decision on shutdown, got %+v err=%v", loaded.Decision, err)
	}
}

func TestTopicAllowlistProgressAndDecisionUseCases(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	txRunner := newFakeTxRunner()
	b := usecases.New(txRunner, usecases.WithClock(func() time.Time { return now }))

	if _, err := b.Topics.Create(ctx, "Ops", "Operations"); err != nil {
		t.Fatalf("create topic Ops: %v", err)
	}
	if _, err := b.Topics.Create(ctx, "ops", "Duplicate"); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("expected duplicate topic conflict, got %v", err)
	}
	if _, err := b.Topics.Create(ctx, "Café", "Coffee"); err != nil {
		t.Fatalf("create topic Café: %v", err)
	}

	restricted := true
	ticker, key, err := b.Tickers.CreateWithTopics(ctx, "Restricted", "", nil, &restricted, []string{"ops"})
	if err != nil {
		t.Fatalf("create restricted ticker: %v", err)
	}
	if !ticker.TopicsRestricted || len(ticker.AllowedTopics) != 1 || ticker.AllowedTopics[0] != "Ops" {
		t.Fatalf("unexpected ticker: %+v", ticker)
	}

	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "NoTopic"}); !errors.Is(err, entities.ErrTickerTopicForbidden) {
		t.Fatalf("expected 403 for untopicked restricted ticker, got %v", err)
	}
	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Other", Topics: []string{"café"}}); !errors.Is(err, entities.ErrTickerTopicForbidden) {
		t.Fatalf("expected 403 for disallowed existing topic, got %v", err)
	}
	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Probe", Topics: []string{"nonexistent"}}); !errors.Is(err, entities.ErrTickerTopicForbidden) {
		t.Fatalf("expected 403 probing protection for non-existing topic, got %v", err)
	}

	tick, err := b.Notifications.Create(ctx, key, entities.Content{Title: "Allowed", Topics: []string{"OPS", "ops"}})
	if err != nil || len(tick.Topics) != 1 || tick.Topics[0] != "Ops" {
		t.Fatalf("expected canonicalized Ops topic, got %+v err=%v", tick.Topics, err)
	}

	// Progress immutability & child topic rejection
	title := "Job"
	pct := 10.0
	if _, _, err := b.Progress.Upsert(ctx, key, "job-1", entities.ProgressInput{
		Title:        &title,
		Topics:       &[]string{"ops"},
		Sequence:     1,
		ProgressType: entities.ProgressPercentage,
		Percentage:   &pct,
	}); err != nil {
		t.Fatalf("create progress: %v", err)
	}
	pct2 := 50.0
	if _, _, err := b.Progress.Upsert(ctx, key, "job-1", entities.ProgressInput{
		Sequence:   2,
		Percentage: &pct2,
		Topics:     &[]string{"café"},
	}); !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("expected conflict changing progress topics, got %v", err)
	}
	if _, _, err := b.Progress.Upsert(ctx, key, "job-1", entities.ProgressInput{
		Sequence:   2,
		Percentage: &pct2,
	}); err != nil {
		t.Fatalf("omitted topics on progress update should succeed: %v", err)
	}
	zero := 0.0
	if _, _, err := b.Progress.Upsert(ctx, key, "job-2", entities.ProgressInput{
		Title:        &title,
		Topics:       &[]string{"ops"},
		Sequence:     1,
		ProgressType: entities.ProgressPercentage,
		Percentage:   &zero,
	}); err != nil {
		t.Fatalf("create progress job-2: %v", err)
	}
	alloc := 50.0
	if _, _, err := b.Progress.Upsert(ctx, key, "job-2.child", entities.ProgressInput{
		Title:      &title,
		Sequence:   1,
		Allocation: &alloc,
		Topics:     &[]string{"ops"},
	}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for child topics, got %v", err)
	}

	// Decision retry idempotency after topic deletion
	deadline := now.Add(time.Minute).Format(time.RFC3339Nano)
	dIn := entities.DecisionInput{
		RequestID:  "dec-1",
		Title:      "Proceed?",
		Topics:     []string{"ops"},
		DeadlineAt: &deadline,
		Options:    []entities.DecisionOption{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No"}},
	}
	createdDec, created, err := b.Decisions.Create(ctx, key, dIn, false)
	if err != nil || !created {
		t.Fatalf("create decision: %v created=%v", err, created)
	}
	deleted, err := b.Topics.Delete(ctx, "OPS")
	if err != nil || !deleted {
		t.Fatalf("delete Ops topic: deleted=%v err=%v", deleted, err)
	}
	replayedDec, created2, err := b.Decisions.Create(ctx, key, dIn, false)
	if err != nil || created2 || replayedDec.ID != createdDec.ID {
		t.Fatalf("expected idempotent decision replay after topic deletion, got id=%s created=%v err=%v", replayedDec.ID, created2, err)
	}
	if _, err := b.Notifications.Create(ctx, key, entities.Content{Title: "AfterDelete", Topics: []string{"ops"}}); !errors.Is(err, entities.ErrTickerTopicForbidden) {
		t.Fatalf("expected 403 after Ops deleted from restricted ticker, got %v", err)
	}
}

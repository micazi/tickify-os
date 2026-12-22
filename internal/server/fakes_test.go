package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/data/realtime"
	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

// These doubles implement only the port methods the presentation tests reach.
// Unimplemented methods come from embedded nil interfaces and panic if called,
// which makes an unexpected dependency visible in a failing test.

const testSecret = "server-unit-test-secret-with-32-plus-bytes"

var testNow = time.Date(2026, time.November, 29, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu            sync.Mutex
	tickers       map[string]entities.Ticker // key digest -> Ticker
	tickerErr     error
	topics        map[string]entities.Topic // lower name -> Topic
	sessions      map[string]int64          // session hash -> session version
	sessionErr    error
	account       entities.AdminAccount
	notifications []entities.Tick
	devices       map[string]entities.ConnectedDevice // tokenHash -> device
	pairings      map[string]entities.DevicePairing   // id -> pairing
	push          entities.PushSettings
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		tickers:  map[string]entities.Ticker{},
		topics:   map[string]entities.Topic{},
		sessions: map[string]int64{},
		account:  entities.AdminAccount{Username: "admin", TimeZone: "UTC"},
		devices:  map[string]entities.ConnectedDevice{},
		pairings: map[string]entities.DevicePairing{},
	}
}

func (s *fakeStore) addDevice(rawToken string, dev entities.ConnectedDevice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices[entities.DeviceTokenHash(rawToken)] = dev
}

func (s *fakeStore) revokeDeviceByID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h, d := range s.devices {
		if d.ID == id {
			delete(s.devices, h)
		}
	}
}

func (s *fakeStore) addTicker(key string, ticker entities.Ticker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickers[entities.TickerKeyDigest(key)] = ticker
}

func (s *fakeStore) addSession(value string, version int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[entities.SessionHash(value)] = version
}

func (s *fakeStore) revokeSession(value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, entities.SessionHash(value))
}

func (s *fakeStore) Write(_ context.Context, fn func(ports.WriteTx) error) error {
	return fn(fakeTx{s})
}

func (s *fakeStore) Read(_ context.Context, fn func(ports.ReadTx) error) error {
	return fn(fakeTx{s})
}

type fakeTx struct{ s *fakeStore }

func (tx fakeTx) Tickers() ports.TickerRepository             { return fakeTickers{tx.s} }
func (tx fakeTx) Topics() ports.TopicRepository               { return fakeTopics{tx.s} }
func (tx fakeTx) Admin() ports.AdminRepository                { return fakeAdmin{s: tx.s} }
func (tx fakeTx) Notifications() ports.NotificationRepository { return fakeNotifications{tx.s} }
func (fakeTx) Progress() ports.ProgressRepository             { return nil }
func (fakeTx) Decisions() ports.DecisionRepository            { return nil }
func (fakeTx) HistoryWriter() ports.HistoryWriter             { return nil }

func (fakeTx) Feed() ports.FeedRepository             { return nil }
func (fakeTx) Appearance() ports.AppearanceRepository { return nil }
func (tx fakeTx) Devices() ports.DeviceRepository     { return fakeDevices{s: tx.s} }

type fakeTickers struct{ s *fakeStore }

func (r fakeTickers) Insert(_ context.Context, ticker entities.Ticker, digest string) (entities.Ticker, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	ticker.ID = "ticker-" + strconv.Itoa(len(r.s.tickers)+1)
	r.s.tickers[digest] = ticker
	return ticker, nil
}

func (r fakeTickers) FindByKeyDigest(_ context.Context, digest string) (entities.Ticker, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.tickerErr != nil {
		return entities.Ticker{}, r.s.tickerErr
	}
	ticker, ok := r.s.tickers[digest]
	if !ok {
		return entities.Ticker{}, entities.ErrNotFound
	}
	return ticker, nil
}

func (r fakeTickers) FindByID(_ context.Context, id string) (entities.Ticker, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, ticker := range r.s.tickers {
		if ticker.ID == id {
			return ticker, nil
		}
	}
	return entities.Ticker{}, entities.ErrNotFound
}

func (r fakeTickers) List(context.Context) ([]entities.Ticker, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]entities.Ticker, 0, len(r.s.tickers))
	for _, ticker := range r.s.tickers {
		out = append(out, ticker)
	}
	return out, nil
}

func (r fakeTickers) UpdateTopics(_ context.Context, id string, restricted bool, allowedTopics []string) (entities.Ticker, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for digest, ticker := range r.s.tickers {
		if ticker.ID == id {
			ticker.TopicsRestricted = restricted
			ticker.AllowedTopics = append([]string{}, allowedTopics...)
			r.s.tickers[digest] = ticker
			return ticker, nil
		}
	}
	return entities.Ticker{}, entities.ErrNotFound
}

func (fakeTickers) Revoke(context.Context, string, time.Time) (bool, error) {
	return false, errors.New("fake: Revoke not implemented")
}

type fakeTopics struct{ s *fakeStore }

func (r fakeTopics) Insert(_ context.Context, topic entities.Topic) (entities.Topic, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	lower := strings.ToLower(topic.Name)
	if _, exists := r.s.topics[lower]; exists {
		return entities.Topic{}, entities.Conflict("topic already exists")
	}
	r.s.topics[lower] = topic
	return topic, nil
}

func (r fakeTopics) List(context.Context) ([]entities.Topic, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]entities.Topic, 0, len(r.s.topics))
	for _, topic := range r.s.topics {
		out = append(out, topic)
	}
	return out, nil
}

func (r fakeTopics) Delete(_ context.Context, name string) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	lower := strings.ToLower(name)
	if _, ok := r.s.topics[lower]; !ok {
		return false, nil
	}
	delete(r.s.topics, lower)
	return true, nil
}

func (r fakeTopics) FindByNames(_ context.Context, names []string) ([]entities.Topic, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]entities.Topic, 0, len(names))
	for _, name := range names {
		if topic, ok := r.s.topics[strings.ToLower(name)]; ok {
			out = append(out, topic)
		}
	}
	return out, nil
}

type fakeAdmin struct {
	ports.AdminRepository
	s *fakeStore
}

func (r fakeAdmin) SessionActive(_ context.Context, hash string, version, _ int64) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.sessionErr != nil {
		return false, r.s.sessionErr
	}
	stored, ok := r.s.sessions[hash]
	return ok && stored == version, nil
}

func (r fakeAdmin) GetAccount(context.Context) (entities.AdminAccount, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.account, nil
}

type fakeDevices struct {
	ports.DeviceRepository
	s *fakeStore
}

func (r fakeDevices) FindDeviceByTokenHash(_ context.Context, tokenHash string) (entities.ConnectedDevice, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	dev, ok := r.s.devices[tokenHash]
	if !ok {
		return entities.ConnectedDevice{}, entities.ErrNotFound
	}
	return dev, nil
}

func (r fakeDevices) FindDeviceByID(_ context.Context, id string) (entities.ConnectedDevice, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for _, dev := range r.s.devices {
		if dev.ID == id {
			return dev, nil
		}
	}
	return entities.ConnectedDevice{}, entities.ErrNotFound
}

func (r fakeDevices) TouchDeviceLastSeen(context.Context, string, int64, int64) error { return nil }

func (r fakeDevices) ListDevices(context.Context) ([]entities.ConnectedDevice, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	out := make([]entities.ConnectedDevice, 0, len(r.s.devices))
	for _, dev := range r.s.devices {
		out = append(out, dev)
	}
	return out, nil
}

func (r fakeDevices) FindPairingByID(_ context.Context, id string) (entities.DevicePairing, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	p, ok := r.s.pairings[id]
	if !ok {
		return entities.DevicePairing{}, entities.ErrNotFound
	}
	return p, nil
}

func (r fakeDevices) CancelPairing(_ context.Context, id string) (bool, bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	p, ok := r.s.pairings[id]
	if !ok {
		return false, false, nil
	}
	if p.ConsumedAt != nil {
		return false, true, nil
	}
	delete(r.s.pairings, id)
	return true, true, nil
}

func (r fakeDevices) RenameDevice(_ context.Context, id, name string) (entities.ConnectedDevice, bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for h, dev := range r.s.devices {
		if dev.ID == id {
			dev.Name = name
			r.s.devices[h] = dev
			return dev, true, nil
		}
	}
	return entities.ConnectedDevice{}, false, nil
}

func (r fakeDevices) DeleteDevice(_ context.Context, id string) (bool, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	for h, dev := range r.s.devices {
		if dev.ID == id {
			delete(r.s.devices, h)
			return true, nil
		}
	}
	return false, nil
}

type fakeNotifications struct{ s *fakeStore }

func (r fakeNotifications) Insert(_ context.Context, tick entities.Tick, now time.Time) (entities.Tick, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	tick.ID = "tick-" + strconv.Itoa(len(r.s.notifications)+1)
	tick.EventSequence = int64(len(r.s.notifications) + 1)
	tick.CreatedAt = now.UTC().Format(time.RFC3339Nano)
	tick.UpdatedAt = tick.CreatedAt
	r.s.notifications = append(r.s.notifications, tick)
	return tick, nil
}

// signSession mints a cookie in the documented session format:
// base64url("<expires>.<version>.<nonce>.<base64url(HMAC-SHA256(secret, payload))>").
func signSession(secret string, expires time.Time, version int64, nonce string) string {
	payload := strconv.FormatInt(expires.Unix(), 10) + "." + strconv.FormatInt(version, 10) + "." + nonce
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))))
}

type testServer struct {
	*Server
	store   *fakeStore
	hub     *realtime.Hub
	handler http.Handler
}

func (ts *testServer) Handler() http.Handler            { return ts.handler }
func (ts *testServer) BeginShutdown()                   { ts.hub.Close() }
func (ts *testServer) ShutdownChannel() <-chan struct{} { return ts.hub.Done() }

func newUnitServer(t *testing.T, mutate func(*Config)) *testServer {
	t.Helper()
	store := newFakeStore()
	hub := realtime.NewHub()
	uc := usecases.New(store,
		usecases.WithClock(func() time.Time { return testNow }),
		usecases.WithSecretKey(testSecret),
		usecases.WithEventPublisher(hub),
	)
	cfg := Config{}
	if mutate != nil {
		mutate(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler, err := s.Bind(Runtime{UseCases: uc, Hub: hub})
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	t.Cleanup(hub.Close)
	return &testServer{Server: s, store: store, hub: hub, handler: handler}
}

// validSession registers and returns a signed, unexpired session cookie value.
func (ts *testServer) validSession(nonce string) string {
	value := signSession(testSecret, testNow.Add(time.Hour), 1, nonce)
	ts.store.addSession(value, 1)
	return value
}

type requestOption func(*http.Request)

func withHeader(name, value string) requestOption {
	return func(r *http.Request) { r.Header.Add(name, value) }
}

func withCookie(value string) requestOption {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookieName, Value: value}) }
}

func (ts *testServer) do(method, target, body string, opts ...requestOption) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	for _, opt := range opts {
		opt(r)
	}
	w := httptest.NewRecorder()
	ts.Handler().ServeHTTP(w, r)
	return w
}

func (tx fakeTx) Push() ports.PushRepository { return fakePush{s: tx.s} }

type fakePush struct {
	ports.PushRepository
	s *fakeStore
}

func (r fakePush) GetSettings(context.Context) (entities.PushSettings, error) {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	return r.s.push, nil
}

func (r fakePush) SetSignKey(_ context.Context, encrypted string) error {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.push.SignKeyEnc = encrypted
	return nil
}

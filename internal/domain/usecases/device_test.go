package usecases_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
	"github.com/micazi/tickify-os/internal/domain/usecases"
)

type memDeviceStore struct {
	mu          sync.Mutex
	inReadTx    bool
	account     entities.AdminAccount
	pairings    map[string]entities.DevicePairing
	devices     map[string]entities.ConnectedDevice
	tokenHashes map[string]string // tokenHash -> deviceID
	push        entities.PushSettings
}

func newMemDeviceStore(adminPassword string) *memDeviceStore {
	s := &memDeviceStore{
		account: entities.AdminAccount{
			Username:       "admin",
			SessionVersion: 1,
			TimeZone:       "Europe/Rome",
			Language:       "en",
			ThemeMode:      "system",
		},
		pairings:    map[string]entities.DevicePairing{},
		devices:     map[string]entities.ConnectedDevice{},
		tokenHashes: map[string]string{},
	}
	b := usecases.New(s)
	if err := b.Admin.Bootstrap(context.Background(), "admin", adminPassword); err != nil {
		panic(err)
	}
	return s
}

func (s *memDeviceStore) Write(_ context.Context, fn func(ports.WriteTx) error) error {
	s.mu.Lock()
	if s.inReadTx {
		s.mu.Unlock()
		panic("deadlock: Write called while ReadTx is open")
	}
	s.mu.Unlock()
	return fn(memDeviceTx{s})
}

func (s *memDeviceStore) Read(_ context.Context, fn func(ports.ReadTx) error) error {
	s.mu.Lock()
	s.inReadTx = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inReadTx = false
		s.mu.Unlock()
	}()
	return fn(memDeviceTx{s})
}

type memDeviceTx struct{ s *memDeviceStore }

func (memDeviceTx) Tickers() ports.TickerRepository             { return nil }
func (memDeviceTx) Topics() ports.TopicRepository               { return nil }
func (memDeviceTx) Notifications() ports.NotificationRepository { return nil }
func (memDeviceTx) Progress() ports.ProgressRepository          { return nil }
func (memDeviceTx) Decisions() ports.DecisionRepository         { return nil }
func (memDeviceTx) Feed() ports.FeedRepository                  { return nil }
func (memDeviceTx) Appearance() ports.AppearanceRepository      { return nil }
func (memDeviceTx) HistoryWriter() ports.HistoryWriter          { return nil }
func (t memDeviceTx) Admin() ports.AdminRepository              { return memAdminRepo{s: t.s} }
func (t memDeviceTx) Devices() ports.DeviceRepository           { return memDeviceRepo{t.s} }
func (t memDeviceTx) Push() ports.PushRepository                { return memPushRepo{s: t.s} }

type memPushRepo struct {
	ports.PushRepository
	s *memDeviceStore
}

func (r memPushRepo) GetSettings(context.Context) (entities.PushSettings, error) {
	return r.s.push, nil
}
func (r memPushRepo) SetSignKey(_ context.Context, encrypted string) error {
	r.s.push.SignKeyEnc = encrypted
	return nil
}

func (r memDeviceRepo) SetDevicePushToken(_ context.Context, id string, env entities.PushEnv, token string, _ int64) (bool, error) {
	d, ok := r.s.devices[id]
	if !ok {
		return false, nil
	}
	d.PushEnv, d.PushToken, d.PushStatus = env, token, entities.DevicePushStatusNone
	r.s.devices[id] = d
	return true, nil
}

func (r memDeviceRepo) ClearDevicePushToken(_ context.Context, id string, _ int64) (bool, error) {
	d, ok := r.s.devices[id]
	if !ok {
		return false, nil
	}
	d.PushEnv, d.PushToken, d.PushStatus = "", "", entities.DevicePushStatusNone
	r.s.devices[id] = d
	return true, nil
}

func (r memDeviceRepo) SetDevicePushStatus(_ context.Context, id string, status entities.DevicePushStatus) error {
	d := r.s.devices[id]
	d.PushStatus = status
	r.s.devices[id] = d
	return nil
}

type memAdminRepo struct {
	ports.AdminRepository
	s *memDeviceStore
}

func (r memAdminRepo) BootstrapAccount(_ context.Context, username, passwordHash string) error {
	r.s.account.Username = username
	r.s.account.PasswordHash = passwordHash
	return nil
}

func (r memAdminRepo) GetAccount(context.Context) (entities.AdminAccount, error) {
	return r.s.account, nil
}

func (r memAdminRepo) SessionVersion(context.Context) (int64, error) {
	return r.s.account.SessionVersion, nil
}

func (r memAdminRepo) CreateSession(context.Context, string, int64, string, int64, int64) error {
	return nil
}

type memDeviceRepo struct{ s *memDeviceStore }

func (r memDeviceRepo) PrunePairings(_ context.Context, cutoffUnix int64) error {
	for id, p := range r.s.pairings {
		if (p.ConsumedAt != nil && *p.ConsumedAt <= cutoffUnix) || p.ExpiresAt <= cutoffUnix {
			delete(r.s.pairings, id)
		}
	}
	return nil
}

func (r memDeviceRepo) CountPendingPairings(_ context.Context, nowUnix int64) (int, error) {
	count := 0
	for _, p := range r.s.pairings {
		if p.ConsumedAt == nil && p.ExpiresAt > nowUnix {
			count++
		}
	}
	return count, nil
}

func (r memDeviceRepo) CreatePairing(_ context.Context, id, codeHash string, createdAt, expiresAt int64) error {
	r.s.pairings[id] = entities.DevicePairing{
		ID:        id,
		CodeHash:  codeHash,
		CreatedAt: createdAt,
		ExpiresAt: expiresAt,
	}
	return nil
}

func (r memDeviceRepo) FindPairingByID(_ context.Context, id string) (entities.DevicePairing, error) {
	p, ok := r.s.pairings[id]
	if !ok {
		return entities.DevicePairing{}, entities.ErrNotFound
	}
	if p.Device != nil {
		if d, exists := r.s.devices[p.Device.ID]; exists {
			copyDev := d
			p.Device = &copyDev
		} else {
			p.Device = nil
		}
	}
	return p, nil
}

func (r memDeviceRepo) FindPendingPairingByHash(_ context.Context, codeHash string, nowUnix int64) (string, error) {
	for _, p := range r.s.pairings {
		if p.CodeHash == codeHash && p.ConsumedAt == nil && p.ExpiresAt > nowUnix {
			return p.ID, nil
		}
	}
	return "", entities.ErrNotFound
}

func (r memDeviceRepo) ConsumePairing(_ context.Context, pairingID, deviceID string, consumedAt, nowUnix int64) (bool, error) {
	p, ok := r.s.pairings[pairingID]
	if !ok || p.ConsumedAt != nil || p.ExpiresAt <= nowUnix {
		return false, nil
	}
	d, ok := r.s.devices[deviceID]
	if !ok {
		return false, errors.New("fk violation: device missing")
	}
	p.ConsumedAt = &consumedAt
	copyDev := d
	p.Device = &copyDev
	r.s.pairings[pairingID] = p
	return true, nil
}

func (r memDeviceRepo) CancelPairing(_ context.Context, id string) (bool, bool, error) {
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

func (r memDeviceRepo) InsertDevice(_ context.Context, dev entities.ConnectedDevice, tokenHash string, createdAtUnix int64) (entities.ConnectedDevice, error) {
	stamp := time.Unix(createdAtUnix, 0).UTC().Format(time.RFC3339)
	dev.CreatedAt = stamp
	dev.LastSeenAt = stamp
	dev.LastSeenUnix = createdAtUnix
	r.s.devices[dev.ID] = dev
	r.s.tokenHashes[tokenHash] = dev.ID
	return dev, nil
}

func (r memDeviceRepo) FindDeviceByTokenHash(_ context.Context, tokenHash string) (entities.ConnectedDevice, error) {
	id, ok := r.s.tokenHashes[tokenHash]
	if !ok {
		return entities.ConnectedDevice{}, entities.ErrNotFound
	}
	dev, ok := r.s.devices[id]
	if !ok {
		return entities.ConnectedDevice{}, entities.ErrNotFound
	}
	return dev, nil
}

func (r memDeviceRepo) FindDeviceByID(_ context.Context, id string) (entities.ConnectedDevice, error) {
	dev, ok := r.s.devices[id]
	if !ok {
		return entities.ConnectedDevice{}, entities.ErrNotFound
	}
	return dev, nil
}

func (r memDeviceRepo) TouchDeviceLastSeen(_ context.Context, id string, nowUnix, staleBeforeUnix int64) error {
	dev, ok := r.s.devices[id]
	if !ok || dev.LastSeenUnix > staleBeforeUnix {
		return nil
	}
	dev.LastSeenUnix = nowUnix
	dev.LastSeenAt = time.Unix(nowUnix, 0).UTC().Format(time.RFC3339)
	r.s.devices[id] = dev
	return nil
}

func (r memDeviceRepo) ListDevices(context.Context) ([]entities.ConnectedDevice, error) {
	out := make([]entities.ConnectedDevice, 0, len(r.s.devices))
	for _, d := range r.s.devices {
		out = append(out, d)
	}
	return out, nil
}

func (r memDeviceRepo) RenameDevice(_ context.Context, id, name string) (entities.ConnectedDevice, bool, error) {
	dev, ok := r.s.devices[id]
	if !ok {
		return entities.ConnectedDevice{}, false, nil
	}
	dev.Name = name
	r.s.devices[id] = dev
	return dev, true, nil
}

func (r memDeviceRepo) DeleteDevice(_ context.Context, id string) (bool, error) {
	if _, ok := r.s.devices[id]; !ok {
		return false, nil
	}
	delete(r.s.devices, id)
	for h, devID := range r.s.tokenHashes {
		if devID == id {
			delete(r.s.tokenHashes, h)
		}
	}
	return true, nil
}

func (r memDeviceRepo) DeleteAllDevicesAndPairings(context.Context) error {
	clear(r.s.pairings)
	clear(r.s.devices)
	clear(r.s.tokenHashes)
	return nil
}

func (r memDeviceRepo) DeletePendingPairings(context.Context) error {
	for id, p := range r.s.pairings {
		if p.ConsumedAt == nil {
			delete(r.s.pairings, id)
		}
	}
	return nil
}

func TestNormalizePairingCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"ABCD-EFGH-JKMN-PQRS", "ABCDEFGHJKMNPQRS", true},
		{" abcd efgh\tjkmn-pqrs ", "ABCDEFGHJKMNPQRS", true},
		{"iIlL-oO01-2345-6789", "1111000123456789", true},
		{"ABCD-EFGH-JKMN-PQR", "", false},
		{"ABCD-EFGH-JKMN-PQRST", "", false},
		{"ABCD-EFGH-JKMN-PQRU", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := entities.NormalizePairingCode(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("NormalizePairingCode(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestDevicePairingLifecycleAndRateLimit(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	store := newMemDeviceStore("correct-horse-battery")
	b := usecases.New(store, usecases.WithClock(func() time.Time { return now }))

	// Wrong password rejected without creating a pairing.
	if _, err := b.Devices.CreatePairing(ctx, "wrong-password"); !errors.Is(err, entities.ErrInvalidCredentials) {
		t.Fatalf("CreatePairing wrong password err = %v, want ErrInvalidCredentials", err)
	}

	// Valid password creates 5-minute Crockford code.
	created, err := b.Devices.CreatePairing(ctx, "correct-horse-battery")
	if err != nil {
		t.Fatalf("CreatePairing: %v", err)
	}
	if created.ExpiresInSeconds != 300 || len(created.Code) != 19 {
		t.Fatalf("unexpected pairing: %+v", created)
	}

	// 10 bad pairing attempts trigger rate limit.
	for i := 0; i < 10; i++ {
		if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: "0000-0000-0000-0000"}); !errors.Is(err, entities.ErrInvalidPairingCode) {
			t.Fatalf("bad attempt %d err = %v, want ErrInvalidPairingCode", i, err)
		}
	}
	if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: created.Code}); !errors.Is(err, entities.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}

	// Wrong password on CreatePairing must NOT reset the exchange rate limiter.
	if _, err := b.Devices.CreatePairing(ctx, "wrong-password"); !errors.Is(err, entities.ErrInvalidCredentials) {
		t.Fatalf("CreatePairing wrong password err = %v", err)
	}
	if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: created.Code}); !errors.Is(err, entities.ErrRateLimited) {
		t.Fatalf("wrong password reset limiter: %v", err)
	}

	// Valid CreatePairing resets the exchange limiter.
	created2, err := b.Devices.CreatePairing(ctx, "correct-horse-battery")
	if err != nil {
		t.Fatalf("CreatePairing 2: %v", err)
	}
	// Exchange with lowercase/ambiguous characters.
	ambiguous := strings.ToLower(strings.ReplaceAll(created2.Code, "1", "l"))
	paired, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{
		Code:       ambiguous,
		DeviceName: "iPhone 16 Pro",
		Platform:   "ios",
		AppVersion: "1.0.0",
	})
	if err != nil {
		t.Fatalf("PairDevice: %v", err)
	}
	if !strings.HasPrefix(paired.Token, "tkd_") || paired.ServerTimeZone != "Europe/Rome" {
		t.Fatalf("unexpected paired result: %+v", paired)
	}

	// Replay returns uniform ErrInvalidPairingCode.
	if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{Code: created2.Code}); !errors.Is(err, entities.ErrInvalidPairingCode) {
		t.Fatalf("replay err = %v, want ErrInvalidPairingCode", err)
	}

	// Status remains observable during 15-minute grace window.
	status, found, err := b.Devices.GetPairingStatus(ctx, created2.ID)
	if err != nil || !found || status.Status != entities.PairingStatusPaired || status.Device == nil {
		t.Fatalf("GetPairingStatus = (%+v, %v, %v)", status, found, err)
	}

	// AuthenticateDevice loads TimeZone & non-spoofable Actor, and bumps last_seen_at after 5m without nesting WriteTx in ReadTx.
	principal, err := b.Devices.AuthenticateDevice(ctx, paired.Token)
	if err != nil {
		t.Fatalf("AuthenticateDevice: %v", err)
	}
	if principal.TimeZone != "Europe/Rome" || principal.Actor != "admin (iPhone 16 Pro)" {
		t.Fatalf("principal = %+v", principal)
	}

	now = now.Add(6 * time.Minute)
	if _, err := b.Devices.AuthenticateDevice(ctx, paired.Token); err != nil {
		t.Fatalf("AuthenticateDevice after 6m: %v", err)
	}
	if dev := store.devices[paired.Device.ID]; dev.LastSeenUnix != now.Unix() {
		t.Fatalf("last_seen_unix = %d, want %d", dev.LastSeenUnix, now.Unix())
	}
	if !b.Devices.ValidateDeviceToken(ctx, paired.Token) {
		t.Fatal("ValidateDeviceToken returned false")
	}

	// CancelPairing on consumed pairing returns conflict (existed=true, err=ErrConflict).
	if existed, err := b.Devices.CancelPairing(ctx, created2.ID); !existed || !errors.Is(err, entities.ErrConflict) {
		t.Fatalf("CancelPairing consumed = (%v, %v), want (true, ErrConflict)", existed, err)
	}
}

func TestDevicePairPlatformVersionValidation(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store := newMemDeviceStore("strong-password-123")
	b := usecases.New(store, usecases.WithClock(func() time.Time { return now }), usecases.WithSecretKey("test-secret-key-with-at-least-32-bytes"))
	ctx := context.Background()

	created, err := b.Devices.CreatePairing(ctx, "strong-password-123")
	if err != nil {
		t.Fatalf("CreatePairing: %v", err)
	}

	if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{
		Code:            created.Code,
		Platform:        "android",
		PlatformVersion: strings.Repeat("1", 65),
	}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("overlong platform_version err = %v, want ErrInvalidInput", err)
	}
	if _, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{
		Code:            created.Code,
		Platform:        "ios",
		PlatformVersion: "18\n1",
	}); !errors.Is(err, entities.ErrInvalidInput) {
		t.Fatalf("control-char platform_version err = %v, want ErrInvalidInput", err)
	}

	paired, err := b.Devices.PairDevice(ctx, entities.PairDeviceInput{
		Code:            created.Code,
		DeviceName:      "Pixel 9",
		Platform:        "android",
		PlatformVersion: "  15  ",
		AppVersion:      "1.2.3",
	})
	if err != nil {
		t.Fatalf("PairDevice with valid platform_version: %v", err)
	}
	if paired.Device.PlatformVersion != "15" {
		t.Fatalf("PlatformVersion = %q, want %q", paired.Device.PlatformVersion, "15")
	}
}

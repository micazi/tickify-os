package usecases

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	mrand "math/rand/v2"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/micazi/tickify-os/internal/domain/entities"
	"github.com/micazi/tickify-os/internal/domain/ports"
)

// DefaultRelayURL is the push relay used when PUSH_RELAY_URL is not set.
const DefaultRelayURL = "https://relay.tickify.dev"

const (
	pushBatchTargets   = 20
	pushOutboxLifetime = 10 * time.Minute
	pushMaxBackoff     = 2 * time.Minute
	pushTickQueueSize  = 256
	relayRefreshEvery  = 10 * time.Minute
	maxPushTokenLen    = 4096
	maxRelayKeyLen     = 256
)

// PushUseCases manages end-to-end encrypted pushes through the opt-in push relay.
// It never sends plaintext: every alert is sealed for one device with sealed-v1.
type PushUseCases struct {
	txRunner  ports.TransactionRunner
	clock     ports.Clock
	secretKey string
	gateway   ports.PushGateway
	relayURL  string
	ticks     chan entities.Tick
	wake      chan struct{}
	onError   func(op string, err error)
}

func newPushUseCases(txRunner ports.TransactionRunner, clock ports.Clock, secretKey string, gateway ports.PushGateway, relayURL string) *PushUseCases {
	if relayURL == "" {
		relayURL = DefaultRelayURL
	}
	return &PushUseCases{
		txRunner:  txRunner,
		clock:     clock,
		secretKey: secretKey,
		gateway:   gateway,
		relayURL:  strings.TrimRight(relayURL, "/"),
		ticks:     make(chan entities.Tick, pushTickQueueSize),
		wake:      make(chan struct{}, 1),
	}
}

// OnError registers a callback for background delivery errors (for structured logging).
func (uc *PushUseCases) OnError(fn func(op string, err error)) { uc.onError = fn }

func (uc *PushUseCases) report(op string, err error) {
	if err != nil && uc.onError != nil {
		uc.onError(op, err)
	}
}

// RelayURL returns the configured relay base URL.
func (uc *PushUseCases) RelayURL() string { return uc.relayURL }

// ---- secrets at rest ----

func pushAEAD(secretKey string) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, []byte(secretKey))
	_, _ = mac.Write([]byte("tickify/push/encryption/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptPushSecret(secretKey string, plain []byte) (string, error) {
	aead, err := pushAEAD(secretKey)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, nil)), nil
}

func decryptPushSecret(secretKey, encoded string) ([]byte, error) {
	aead, err := pushAEAD(secretKey)
	if err != nil {
		return nil, err
	}
	data, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(data) < aead.NonceSize() {
		return nil, errors.New("invalid encrypted push secret")
	}
	return aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], nil)
}

// ensureSignKey returns the server's Ed25519 signing key, creating it on first use.
// If SECRET_KEY changed and the stored key cannot be decrypted, a new key is made;
// devices pinned to the old key must pair again.
func ensureSignKey(ctx context.Context, tx ports.WriteTx, secretKey string) (ed25519.PrivateKey, error) {
	settings, err := tx.Push().GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if settings.SignKeyEnc != "" {
		if seed, err := decryptPushSecret(secretKey, settings.SignKeyEnc); err == nil && len(seed) == ed25519.SeedSize {
			return ed25519.NewKeyFromSeed(seed), nil
		}
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	enc, err := encryptPushSecret(secretKey, seed)
	if err != nil {
		return nil, err
	}
	if err := tx.Push().SetSignKey(ctx, enc); err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func loadSignKey(settings entities.PushSettings, secretKey string) (ed25519.PrivateKey, error) {
	if settings.SignKeyEnc == "" {
		return nil, errors.New("server signing key missing")
	}
	seed, err := decryptPushSecret(secretKey, settings.SignKeyEnc)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("server signing key unreadable")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func signPublicKey(key ed25519.PrivateKey) string {
	return base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// ---- admin: relay key and status ----

func validateRelayKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if !strings.HasPrefix(key, "tkr_") || len(key) < 16 || len(key) > maxRelayKeyLen || hasControlRune(key) || strings.ContainsAny(key, " \t") {
		return "", entities.InvalidInput("relay key must start with tkr_")
	}
	return key, nil
}

func relayKeyPrefix(key string) string {
	if len(key) <= 14 {
		return key
	}
	return key[:14]
}

// Status returns the relay configuration and device readiness summary.
func (uc *PushUseCases) Status(ctx context.Context) (entities.PushRelayStatus, error) {
	var (
		settings entities.PushSettings
		devices  []entities.ConnectedDevice
	)
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		var err error
		if settings, err = r.Push().GetSettings(ctx); err != nil {
			return err
		}
		devices, err = r.Devices().ListDevices(ctx)
		return err
	})
	if err != nil {
		return entities.PushRelayStatus{}, err
	}
	status := entities.PushRelayStatus{
		Configured: settings.RelayKeyEnc != "",
		KeyPrefix:  settings.RelayKeyPrefix,
		RelayURL:   uc.relayURL,
		Check:      settings.Check,
	}
	for _, d := range devices {
		status.DevicesTotal++
		if d.Encrypted() {
			status.DevicesEncrypt++
		}
		switch d.PushState() {
		case entities.DevicePushReady:
			status.DevicesReady++
		case entities.DevicePushUnsupported:
			status.DevicesWaiting++
		}
	}
	return status, nil
}

// SaveRelayKey stores the relay key encrypted at rest, then tests the connection.
func (uc *PushUseCases) SaveRelayKey(ctx context.Context, raw string) (entities.PushRelayStatus, error) {
	key, err := validateRelayKey(raw)
	if err != nil {
		return entities.PushRelayStatus{}, err
	}
	enc, err := encryptPushSecret(uc.secretKey, []byte(key))
	if err != nil {
		return entities.PushRelayStatus{}, err
	}
	if err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		return tx.Push().SetRelayKey(ctx, enc, relayKeyPrefix(key))
	}); err != nil {
		return entities.PushRelayStatus{}, err
	}
	return uc.TestConnection(ctx)
}

// RemoveRelayKey turns relay pushes off and drops anything queued.
func (uc *PushUseCases) RemoveRelayKey(ctx context.Context) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Push().ClearRelayKey(ctx); err != nil {
			return err
		}
		return tx.Push().DeleteAll(ctx)
	})
}

func (uc *PushUseCases) relayConfig(ctx context.Context) (ports.RelayConfig, entities.PushSettings, error) {
	var settings entities.PushSettings
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		var err error
		if settings, err = tx.Push().GetSettings(ctx); err != nil {
			return err
		}
		if settings.InstanceID == "" {
			id, err := newRandomHexID()
			if err != nil {
				return err
			}
			if err := tx.Push().SetInstanceID(ctx, id); err != nil {
				return err
			}
			settings.InstanceID = id
		}
		return nil
	})
	if err != nil {
		return ports.RelayConfig{}, settings, err
	}
	if settings.RelayKeyEnc == "" {
		return ports.RelayConfig{}, settings, entities.ErrRelayNotConfigured
	}
	key, err := decryptPushSecret(uc.secretKey, settings.RelayKeyEnc)
	if err != nil {
		return ports.RelayConfig{}, settings, fmt.Errorf("relay key unreadable (was SECRET_KEY changed?): %w", err)
	}
	return ports.RelayConfig{URL: uc.relayURL, Key: string(key), InstanceID: settings.InstanceID}, settings, nil
}

// TestConnection pings the relay with the stored key and records the answer.
func (uc *PushUseCases) TestConnection(ctx context.Context) (entities.PushRelayStatus, error) {
	if uc.gateway == nil {
		return entities.PushRelayStatus{}, entities.ErrRelayUnreachable
	}
	cfg, _, err := uc.relayConfig(ctx)
	if err != nil {
		return entities.PushRelayStatus{}, err
	}
	check := entities.RelayCheck{At: uc.clock().UTC().Unix()}
	res, pingErr := uc.gateway.Ping(ctx, cfg)
	var limited entities.RelayRateLimitError
	switch {
	case pingErr == nil:
		check.Status = entities.RelayCheckOK
		check.KeyName = res.KeyName
		check.Platforms = res.Platforms
		check.Plan = res.Plan
		check.MonthlyCap = res.MonthlyCap
		check.UsedInMonth = res.UsedInMonth
		check.ResetsAt = res.ResetsAt
	case errors.Is(pingErr, entities.ErrRelayRejected):
		check.Status = entities.RelayCheckRejected
	case errors.As(pingErr, &limited):
		check.Status = entities.RelayCheckRateLimited
	default:
		check.Status = entities.RelayCheckUnreachable
		check.Detail = truncateRunes(pingErr.Error(), 200)
	}
	if err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Push().SaveCheck(ctx, check); err != nil {
			return err
		}
		if check.Status != entities.RelayCheckOK {
			return nil
		}
		// Platforms the relay cannot serve yet (e.g. iOS before APNs is configured) are
		// marked waiting; they clear on the next successful check that includes them.
		devices, err := tx.Devices().ListDevices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			if d.PushToken == "" {
				continue
			}
			supported := slices.Contains(res.Platforms, d.PushEnv.PushPlatform())
			switch {
			case !supported && d.PushStatus != entities.DevicePushStatusUnsupported:
				err = tx.Devices().SetDevicePushStatus(ctx, d.ID, entities.DevicePushStatusUnsupported)
			case supported && d.PushStatus == entities.DevicePushStatusUnsupported:
				err = tx.Devices().SetDevicePushStatus(ctx, d.ID, entities.DevicePushStatusNone)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return entities.PushRelayStatus{}, err
	}
	uc.nudge()
	return uc.Status(ctx)
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// ---- device: push token registration ----

// RegisterDeviceToken stores the device's FCM/APNs token. Tokens are only used for
// devices that paired with an encryption key.
func (uc *PushUseCases) RegisterDeviceToken(ctx context.Context, deviceID, rawEnv, rawToken string) (entities.ConnectedDevice, error) {
	env := entities.PushEnv(strings.TrimSpace(rawEnv))
	if !entities.ValidPushEnv(env) {
		return entities.ConnectedDevice{}, entities.InvalidInput("env must be fcm, apns-sandbox, or apns-production")
	}
	token := strings.TrimSpace(rawToken)
	if token == "" || len(token) > maxPushTokenLen || hasControlRune(token) || strings.ContainsAny(token, " \t") {
		return entities.ConnectedDevice{}, entities.InvalidInput("push token must be 1 to 4096 characters")
	}
	var dev entities.ConnectedDevice
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		found, err := tx.Devices().SetDevicePushToken(ctx, deviceID, env, token, uc.clock().UTC().Unix())
		if err != nil {
			return err
		}
		if !found {
			return entities.ErrInvalidDeviceToken
		}
		dev, err = tx.Devices().FindDeviceByID(ctx, deviceID)
		return err
	})
	return dev, err
}

// ClearDeviceToken removes the device's push token (the app turned push off).
func (uc *PushUseCases) ClearDeviceToken(ctx context.Context, deviceID string) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		_, err := tx.Devices().ClearDevicePushToken(ctx, deviceID, uc.clock().UTC().Unix())
		return err
	})
}

// SendTestPush queues a sealed test alert for one device.
func (uc *PushUseCases) SendTestPush(ctx context.Context, deviceID string) error {
	now := uc.clock().UTC()
	var dev entities.ConnectedDevice
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		settings, err := r.Push().GetSettings(ctx)
		if err != nil {
			return err
		}
		if settings.RelayKeyEnc == "" {
			return entities.ErrRelayNotConfigured
		}
		dev, err = r.Devices().FindDeviceByID(ctx, deviceID)
		return err
	})
	if err != nil {
		return err
	}
	switch dev.PushState() {
	case entities.DevicePushNoKey:
		return entities.Conflict("this device paired without end-to-end encryption; update the app and pair again")
	case entities.DevicePushNoToken:
		return entities.Conflict("this device has not registered for push yet; open the app on it")
	}
	id, err := newRandomHexID()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(pushPlaintext{
		V: 1, IssuedAt: now.Unix(), Event: entities.PushEventTest,
		Tick: pushTick{ID: "test-" + id, Kind: "notification", Ticker: pushTicker{Name: "Tickify"}, Title: "Test push", Message: "End-to-end encryption is working."},
	})
	if err != nil {
		return err
	}
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		_, err := tx.Push().Enqueue(ctx, entities.PushOutboxItem{
			TickID: "test-" + id, Event: entities.PushEventTest, DeviceID: dev.ID, Payload: string(payload),
			Urgent: true, CreatedAt: now.Unix(), NextAttemptAt: now.Unix(),
		})
		return err
	})
	if err == nil {
		uc.nudge()
	}
	return err
}

// ---- alert rules ----

type pushTicker struct {
	Name string `json:"name"`
}

type pushOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type pushTick struct {
	ID         string       `json:"id"`
	Kind       string       `json:"kind"`
	Ticker     pushTicker   `json:"ticker"`
	Title      string       `json:"title,omitempty"`
	Message    string       `json:"message,omitempty"`
	Urgent     bool         `json:"urgent"`
	ImageURL   string       `json:"image_url,omitempty"`
	Options    []pushOption `json:"options,omitempty"`
	DeadlineAt int64        `json:"deadline_at,omitempty"`
	Percent    *float64     `json:"percent,omitempty"`
}

type pushPlaintext struct {
	V         int                `json:"v"`
	IssuedAt  int64              `json:"issued_at"`
	Event     entities.PushEvent `json:"event"`
	Tick      pushTick           `json:"tick"`
	Truncated bool               `json:"truncated,omitempty"`
}

// pushEventFor mirrors the app's alert rules: a new awaiting Decision, a new
// Notification, and a root Progress that completed or failed.
func pushEventFor(t entities.Tick) (entities.PushEvent, bool) {
	switch t.Type {
	case entities.TickDecision:
		if t.Decision != nil && t.Decision.IsAwaiting() {
			return entities.PushEventDecisionAwaiting, true
		}
	case entities.TickNotification:
		return entities.PushEventNotificationNew, true
	case entities.TickProgress:
		if t.Progress == nil || t.Progress.ParentID != nil {
			return "", false
		}
		switch t.Progress.Status {
		case entities.ProgressCompleted:
			return entities.PushEventProgressCompleted, true
		case entities.ProgressFailed:
			return entities.PushEventProgressFailed, true
		}
	}
	return "", false
}

func buildPushPayload(t entities.Tick, event entities.PushEvent, now time.Time) ([]byte, error) {
	p := pushPlaintext{
		V: 1, IssuedAt: now.Unix(), Event: event,
		Tick: pushTick{
			ID: t.ID, Kind: string(t.Type), Ticker: pushTicker{Name: t.TickerName},
			Title: t.Title, Message: t.Message, ImageURL: t.ImageURL,
			Urgent: t.Priority == entities.PriorityUrgent,
		},
	}
	if t.Decision != nil {
		for _, o := range t.Decision.Options {
			p.Tick.Options = append(p.Tick.Options, pushOption{ID: o.ID, Label: o.Label})
		}
		if deadline, err := time.Parse(time.RFC3339, t.Decision.DeadlineAt); err == nil {
			p.Tick.DeadlineAt = deadline.Unix()
		}
	}
	if t.Progress != nil {
		pct := t.Progress.Percentage
		p.Tick.Percent = &pct
	}
	body, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	// Shrink to fit sealed-v1: drop message, then image, then options.
	for _, drop := range []func(){
		func() { p.Tick.Message = "" },
		func() { p.Tick.ImageURL = "" },
		func() { p.Tick.Options = nil },
		func() { p.Tick.Title = truncateRunes(p.Tick.Title, 120) },
	} {
		if len(body) <= maxSealedPlainLen {
			break
		}
		drop()
		p.Truncated = true
		if body, err = json.Marshal(p); err != nil {
			return nil, err
		}
	}
	if len(body) > maxSealedPlainLen {
		return nil, errSealedPlaintextTooLarge
	}
	return body, nil
}

// Publish implements ports.EventPublisher. It never blocks: ticks are handed to the
// background worker, and dropped if its queue is full.
func (uc *PushUseCases) Publish(t entities.Tick) {
	if _, ok := pushEventFor(t); !ok {
		return
	}
	select {
	case uc.ticks <- t:
	default:
		uc.report("push-queue", errors.New("push queue full; alert dropped"))
	}
}

func (uc *PushUseCases) nudge() {
	select {
	case uc.wake <- struct{}{}:
	default:
	}
}

// errAlertUnbuildable marks an alert that no retry can build.
var errAlertUnbuildable = errors.New("push alert cannot be built")

// enqueueTick writes one outbox row per push-ready device. Nothing is queued when
// the relay is not set up.
func (uc *PushUseCases) enqueueTick(ctx context.Context, t entities.Tick) error {
	event, ok := pushEventFor(t)
	if !ok {
		return nil
	}
	now := uc.clock().UTC()
	payload, err := buildPushPayload(t, event, now)
	if err != nil {
		return fmt.Errorf("%w: %w", errAlertUnbuildable, err)
	}
	queued := false
	err = uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		settings, err := tx.Push().GetSettings(ctx)
		if err != nil || settings.RelayKeyEnc == "" {
			return err
		}
		devices, err := tx.Devices().ListDevices(ctx)
		if err != nil {
			return err
		}
		for _, d := range devices {
			if d.PushState() != entities.DevicePushReady {
				continue
			}
			ok, err := tx.Push().Enqueue(ctx, entities.PushOutboxItem{
				TickID: t.ID, Event: event, DeviceID: d.ID, Payload: string(payload),
				Urgent: true, CreatedAt: now.Unix(), NextAttemptAt: now.Unix(),
			})
			if err != nil {
				return err
			}
			queued = queued || ok
		}
		return nil
	})
	if queued {
		uc.nudge()
	}
	return err
}

// ---- delivery ----

// RefreshRelayStatus pings the relay with the stored key and records plan and
// usage, so paired apps can show them. It does nothing while no key is set.
func (uc *PushUseCases) RefreshRelayStatus(ctx context.Context) error {
	if uc.gateway == nil {
		return nil
	}
	var configured bool
	if err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		settings, err := r.Push().GetSettings(ctx)
		configured = settings.RelayKeyEnc != ""
		return err
	}); err != nil || !configured {
		return err
	}
	_, err := uc.TestConnection(ctx)
	return err
}

// Run processes published ticks and delivers the outbox until ctx is cancelled.
// Stopping starts no new send: the one in progress finishes unless send is
// cancelled, and ticks still waiting are written to the outbox.
//
// The worker sleeps until the next delivery attempt is due, or until woken when
// there is nothing to send.
//
// The relay status is refreshed at start and every relayRefreshEvery. A
// non-zero refreshEvery replaces that interval and delays the first refresh by a
// random part of it.
func (uc *PushUseCases) Run(ctx, send context.Context, refreshEvery time.Duration) {
	// Database work is never cut short, so that nothing published is lost.
	db := context.WithoutCancel(ctx)
	var enqueuing, delivering, scheduling, refreshing Backoff
	guard := func(backoff *Backoff, op string, step func() error) {
		var failed error
		panicked := Recover(func() {
			failed = step()
			uc.report(op, failed)
		})
		if panicked != nil {
			_ = Recover(func() { uc.report(op, panicked) })
		}
		// Neither of these is a fault to wait out, and waiting would hold back the
		// alerts behind them. A rejected key is the relay's answer, already acted
		// on; an alert that cannot be built is dropped.
		answered := errors.Is(failed, entities.ErrRelayRejected) || errors.Is(failed, errAlertUnbuildable)
		backoff.Record(panicked != nil || failed != nil && !answered)
	}
	// held is the tick that storage failed to take; intake waits for it.
	var held *entities.Tick
	enqueue := func(t entities.Tick) {
		held = nil
		var err error
		guard(&enqueuing, "push-enqueue", func() error {
			err = uc.enqueueTick(db, t)
			return err
		})
		// A tick that panics is not held, or it could stop intake for good.
		if err != nil && !errors.Is(err, errAlertUnbuildable) {
			held = &t
		}
	}
	deliver := func() {
		if delivering.Wait() == 0 {
			guard(&delivering, "push-deliver", func() error { return uc.deliverDue(ctx, db, send) })
		}
	}
	refresh := func() {
		guard(&refreshing, "push-relay-status", func() error { return uc.RefreshRelayStatus(ctx) })
	}
	// untilDelivery is how long until the outbox needs another look.
	untilDelivery := func() time.Duration {
		if d := max(delivering.Wait(), scheduling.Wait()); d > 0 {
			return d
		}
		var next time.Time
		guard(&scheduling, "push-schedule", func() (err error) {
			next, err = uc.nextAttempt(db)
			return err
		})
		if d := scheduling.Wait(); d > 0 {
			return d
		}
		if next.IsZero() {
			return math.MaxInt64
		}
		// At least a second, so that an alert that cannot be sent does not spin;
		// at most a minute, in case the clock jumps.
		return min(max(next.Sub(uc.clock()), time.Second), time.Minute)
	}

	first := time.Duration(0)
	if refreshEvery <= 0 {
		refreshEvery = relayRefreshEvery
		refresh()
		first = refreshEvery
	} else {
		first = mrand.N(refreshEvery)
	}
	refreshTimer := time.NewTimer(first)
	defer refreshTimer.Stop()
	// Whatever is already due from before a restart goes out now.
	deliver()
	for {
		if held != nil && enqueuing.Wait() == 0 {
			enqueue(*held)
			deliver()
		}
		ticks, wait := uc.ticks, untilDelivery()
		if d := enqueuing.Wait(); d > 0 || held != nil {
			// Ticks stay queued while the outbox cannot take them.
			ticks, wait = nil, min(wait, d)
		}
		var timeout <-chan time.Time
		if wait < math.MaxInt64 {
			timeout = time.After(wait)
		}
		select {
		case <-ctx.Done():
			if held != nil {
				enqueue(*held)
			}
			for {
				select {
				case t := <-uc.ticks:
					enqueue(t)
				default:
					return
				}
			}
		case <-refreshTimer.C:
			refresh()
			refreshTimer.Reset(max(refreshEvery, refreshing.Wait()))
		case t := <-ticks:
			enqueue(t)
			deliver()
		case <-uc.wake:
			deliver()
		case <-timeout:
			deliver()
		}
	}
}

// nextAttempt is when the earliest queued alert is due; zero when nothing can be
// sent until the worker is woken.
func (uc *PushUseCases) nextAttempt(ctx context.Context) (time.Time, error) {
	var next time.Time
	if uc.gateway == nil {
		return next, nil
	}
	err := uc.txRunner.Read(ctx, func(r ports.ReadTx) error {
		settings, err := r.Push().GetSettings(ctx)
		if err != nil || settings.RelayKeyEnc == "" {
			return err
		}
		at, ok, err := r.Push().NextAttempt(ctx)
		if ok {
			next = time.Unix(at, 0)
		}
		return err
	})
	return next, err
}

func pushBackoff(attempts int) time.Duration {
	d := 5 * time.Second << min(attempts, 6)
	return min(d, pushMaxBackoff)
}

func (uc *PushUseCases) collapseKey(tickID string, event entities.PushEvent) string {
	mac := hmac.New(sha256.New, []byte(uc.secretKey))
	_, _ = mac.Write([]byte("tickify/push/collapse/v1:" + tickID + ":" + string(event)))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

// DeliverDue seals and sends every due outbox item. Exposed for tests.
func (uc *PushUseCases) DeliverDue(ctx context.Context) error {
	return uc.deliverDue(ctx, ctx, ctx)
}

// deliverDue starts no further send once stop is cancelled. It reads and writes
// with ctx and calls the relay with send.
func (uc *PushUseCases) deliverDue(stop, ctx, send context.Context) error {
	if uc.gateway == nil {
		return nil
	}
	now := uc.clock().UTC()
	var (
		items    []entities.PushOutboxItem
		settings entities.PushSettings
		devices  []entities.ConnectedDevice
	)
	err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if err := tx.Push().DeleteOlderThan(ctx, now.Add(-pushOutboxLifetime).Unix()); err != nil {
			return err
		}
		var err error
		if settings, err = tx.Push().GetSettings(ctx); err != nil {
			return err
		}
		if settings.RelayKeyEnc == "" {
			return nil
		}
		if items, err = tx.Push().Due(ctx, now.Unix(), 100); err != nil {
			return err
		}
		if len(items) > 0 {
			devices, err = tx.Devices().ListDevices(ctx)
		}
		return err
	})
	if err != nil || len(items) == 0 {
		return err
	}
	cfg, settings, err := uc.relayConfig(ctx)
	if err != nil {
		return err
	}
	signKey, err := loadSignKey(settings, uc.secretKey)
	if err != nil {
		return err
	}
	byID := make(map[string]entities.ConnectedDevice, len(devices))
	for _, d := range devices {
		byID[d.ID] = d
	}

	// Group by (tick, event) so one relay call carries every device for one alert.
	type group struct {
		key   string
		items []entities.PushOutboxItem
	}
	var groups []*group
	index := map[string]*group{}
	for _, it := range items {
		k := it.TickID + "\x00" + string(it.Event)
		g := index[k]
		if g == nil || len(g.items) >= pushBatchTargets {
			g = &group{key: k}
			index[k] = g
			groups = append(groups, g)
		}
		g.items = append(g.items, it)
	}

	for _, g := range groups {
		var (
			sendItems []entities.PushOutboxItem
			targets   []entities.RelayTarget
			drop      []int64
		)
		for _, it := range g.items {
			d, ok := byID[it.DeviceID]
			devPub, keyOK := entities.DecodeX25519PublicKey(d.EncPublicKey)
			if !ok || !keyOK || d.PushToken == "" || d.PushState() == entities.DevicePushUnsupported {
				drop = append(drop, it.ID)
				continue
			}
			sealed, err := sealForDevice(devPub, d.ID, []byte(it.Payload), signKey, nil, nil, nil)
			if err != nil {
				drop = append(drop, it.ID)
				uc.report("push-seal", err)
				continue
			}
			sendItems = append(sendItems, it)
			targets = append(targets, entities.RelayTarget{Platform: d.PushEnv.PushPlatform(), Env: d.PushEnv, Token: d.PushToken, Sealed: sealed})
		}
		if len(drop) > 0 {
			if err := uc.txRunner.Write(ctx, func(tx ports.WriteTx) error { return tx.Push().Delete(ctx, drop) }); err != nil {
				return err
			}
		}
		if len(targets) == 0 {
			continue
		}
		if stop.Err() != nil {
			return nil
		}
		first := sendItems[0]
		results, sendErr := uc.gateway.Push(send, cfg, entities.RelayPushRequest{
			Targets: targets, Urgent: first.Urgent, CollapseKey: uc.collapseKey(first.TickID, first.Event), TTLSeconds: 3600,
		})
		if sendErr != nil && send.Err() != nil {
			// The send was cut off, so it stays queued as it was.
			return nil
		}
		if err := uc.applyResults(ctx, sendItems, results.Targets, sendErr, now); err != nil {
			return err
		}
		if err := uc.saveUsage(ctx, results.Usage, sendErr, now); err != nil {
			return err
		}
		if errors.Is(sendErr, entities.ErrRelayRejected) {
			return sendErr
		}
	}
	return nil
}

// saveUsage records the usage the relay reported with a push, so the status the
// apps see stays current between pings.
func (uc *PushUseCases) saveUsage(ctx context.Context, usage *entities.RelayUsage, sendErr error, now time.Time) error {
	if usage == nil || sendErr != nil {
		return nil
	}
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		settings, err := tx.Push().GetSettings(ctx)
		if err != nil {
			return err
		}
		check := settings.Check
		check.At = now.Unix()
		check.Status = entities.RelayCheckOK
		check.Detail = ""
		check.Plan = usage.Plan
		check.MonthlyCap = usage.MonthlyCap
		check.UsedInMonth = usage.UsedInMonth
		check.ResetsAt = usage.ResetsAt
		return tx.Push().SaveCheck(ctx, check)
	})
}

func (uc *PushUseCases) applyResults(ctx context.Context, items []entities.PushOutboxItem, results []entities.RelayTargetResult, sendErr error, now time.Time) error {
	return uc.txRunner.Write(ctx, func(tx ports.WriteTx) error {
		if sendErr != nil {
			var limited entities.RelayRateLimitError
			if errors.Is(sendErr, entities.ErrRelayRejected) {
				if err := tx.Push().SaveCheck(ctx, entities.RelayCheck{At: now.Unix(), Status: entities.RelayCheckRejected}); err != nil {
					return err
				}
				ids := make([]int64, len(items))
				for i, it := range items {
					ids[i] = it.ID
				}
				return tx.Push().Delete(ctx, ids)
			}
			for _, it := range items {
				next := now.Add(pushBackoff(it.Attempts))
				if errors.As(sendErr, &limited) && limited.RetryAfterSeconds > 0 {
					next = now.Add(time.Duration(limited.RetryAfterSeconds) * time.Second)
				}
				if err := tx.Push().Reschedule(ctx, it.ID, next.Unix(), it.Attempts+1); err != nil {
					return err
				}
			}
			return nil
		}
		var done []int64
		for i, it := range items {
			res := entities.RelayTargetResult{Status: entities.RelayTargetRetry}
			if i < len(results) {
				res = results[i]
			}
			switch res.Status {
			case entities.RelayTargetSent:
				done = append(done, it.ID)
				if err := tx.Devices().SetDevicePushStatus(ctx, it.DeviceID, entities.DevicePushStatusOK); err != nil {
					return err
				}
			case entities.RelayTargetInvalidToken:
				done = append(done, it.ID)
				if _, err := tx.Devices().ClearDevicePushToken(ctx, it.DeviceID, now.Unix()); err != nil {
					return err
				}
			case entities.RelayTargetUnsupported:
				done = append(done, it.ID)
				if err := tx.Devices().SetDevicePushStatus(ctx, it.DeviceID, entities.DevicePushStatusUnsupported); err != nil {
					return err
				}
			default:
				next := now.Add(pushBackoff(it.Attempts))
				if res.RetryAfter > 0 {
					next = now.Add(time.Duration(res.RetryAfter) * time.Second)
				}
				if err := tx.Push().Reschedule(ctx, it.ID, next.Unix(), it.Attempts+1); err != nil {
					return err
				}
			}
		}
		return tx.Push().Delete(ctx, done)
	})
}

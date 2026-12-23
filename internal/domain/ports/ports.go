package ports

import (
	"context"
	"time"

	"github.com/micazi/tickify-os/internal/domain/entities"
)

// Clock supplies the current UTC or local time for domain operations.
type Clock func() time.Time

// HistoryPublisher emits committed History visibility revisions to live subscribers.
type HistoryPublisher interface {
	PublishHistoryRevision(revision int64)
}

// EventPublisher emits committed Tick snapshots to live subscribers.
type EventPublisher interface {
	Publish(tick entities.Tick)
}

// DecisionWaiter coordinates instant wakeups for awaiting Decision requests.
type DecisionWaiter interface {
	Subscribe(decisionID string) (<-chan struct{}, func())
	Notify(decisionID string)
}

// AwaitingDecision identifies an unresolved Decision and its deadline.
type AwaitingDecision struct {
	ID         string
	DeadlineAt string
}

// TransactionRunner executes read or write operations within an atomic transaction.
type TransactionRunner interface {
	Write(ctx context.Context, fn func(WriteTx) error) error
	Read(ctx context.Context, fn func(ReadTx) error) error
}

// ReadTx exposes read-only repository ports inside a transaction.
type ReadTx interface {
	Tickers() TickerRepository
	Topics() TopicRepository
	Progress() ProgressRepository
	Decisions() DecisionRepository
	Feed() FeedRepository
	Admin() AdminRepository
	Appearance() AppearanceRepository
	Devices() DeviceRepository
	Push() PushRepository
}

// WriteTx exposes read/write repository ports inside a write transaction.
type WriteTx interface {
	ReadTx
	Notifications() NotificationRepository
	HistoryWriter() HistoryWriter
}

// TickerRepository persists sending applications and their key digests.
type TickerRepository interface {
	Insert(ctx context.Context, ticker entities.Ticker, keyDigest string) (entities.Ticker, error)
	FindByKeyDigest(ctx context.Context, keyDigest string) (entities.Ticker, error)
	FindByID(ctx context.Context, id string) (entities.Ticker, error)
	List(ctx context.Context) ([]entities.Ticker, error)
	UpdateTopics(ctx context.Context, id string, restricted bool, allowedTopics []string) (entities.Ticker, error)
	Revoke(ctx context.Context, id string, now time.Time) (bool, error)
}

// TopicRepository persists managed Topics.
type TopicRepository interface {
	Insert(ctx context.Context, topic entities.Topic) (entities.Topic, error)
	List(ctx context.Context) ([]entities.Topic, error)
	Delete(ctx context.Context, name string) (bool, error)
	FindByNames(ctx context.Context, names []string) ([]entities.Topic, error)
}

// NotificationRepository persists immutable Notification Ticks.
type NotificationRepository interface {
	Insert(ctx context.Context, tick entities.Tick, now time.Time) (entities.Tick, error)
}

// ProgressRepository persists Progress Ticks and their child hierarchies.
type ProgressRepository interface {
	FindByExternalID(ctx context.Context, tickerID, externalID string) (entities.Tick, string, error)
	FindByID(ctx context.Context, id string, withChildren bool) (entities.Tick, string, error)
	Insert(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error)
	Update(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error)
	Acknowledge(ctx context.Context, id string, now time.Time) error
	ListOngoingIDs(ctx context.Context) ([]string, error)
	RecordEvent(ctx context.Context, tick entities.Tick, now time.Time) (entities.Tick, error)
}

// DecisionRepository persists Decision Ticks, options, and audit history.
type DecisionRepository interface {
	FindByRequestID(ctx context.Context, tickerID, requestID string) (tickID string, requestHash string, err error)
	FindByID(ctx context.Context, id, owner string) (entities.Tick, error)
	Insert(ctx context.Context, tick entities.Tick, requestHash string, now time.Time) (entities.Tick, error)
	Resolve(ctx context.Context, tick entities.Tick, auditEvent entities.DecisionAuditEvent, now time.Time) (entities.Tick, error)
	ListAwaitingDeadlines(ctx context.Context) ([]AwaitingDecision, error)
}

// FeedRepository queries paginated root Ticks.
type FeedRepository interface {
	HistoryWatermark(ctx context.Context) (int64, error)
	HistoryFingerprint(ctx context.Context, selection entities.HistoryCandidates) (entities.HistoryFingerprint, error)
	HistoryHidden(ctx context.Context, id string) (bool, error)
	QueryFeed(ctx context.Context, query entities.FeedQuery, failedCutoff string) (entities.FeedPage, *entities.FeedPosition, error)
}

// HistoryWriter persists a confirmed History visibility change.
type HistoryWriter interface {
	HideHistory(ctx context.Context, selection entities.HistoryCandidates, count int64) (int64, error)
}

// AdminRepository persists administrator credentials, 2FA state, and tracked sessions.
type AdminRepository interface {
	BootstrapAccount(ctx context.Context, username, passwordHash string) error
	GetAccount(ctx context.Context) (entities.AdminAccount, error)
	UpdatePasswordHash(ctx context.Context, expectedCurrentHash, newHash string) (bool, error)
	UpdatePreferences(ctx context.Context, language, themeMode, timeZone string) error
	SessionVersion(ctx context.Context) (int64, error)
	BumpSessionVersion(ctx context.Context) error
	UpdateTOTPLastStep(ctx context.Context, step int64) (bool, error)
	SavePendingTOTP(ctx context.Context, encrypted string, expiresAt int64) error
	EnableTOTP(ctx context.Context, pending string, recoveryHashes []string) (bool, error)
	ConsumeRecoveryCode(ctx context.Context, codeHash string) (bool, error)
	ReplaceRecoveryCodes(ctx context.Context, recoveryHashes []string) error
	RecoveryCodeCount(ctx context.Context) (int, error)
	DisableTOTP(ctx context.Context) error
	ResetSecurity(ctx context.Context, passwordHash string) (bool, error)
	CreateSession(ctx context.Context, hash string, version int64, userAgent string, createdAt, expiresAt int64) error
	SessionActive(ctx context.Context, hash string, version, now int64) (bool, error)
	DeleteSession(ctx context.Context, hash string) error
	DeleteOtherSessions(ctx context.Context, currentHash string) error
	ActiveSessions(ctx context.Context, currentHash string, now int64) ([]entities.AdminSession, error)
}

// AppearanceRepository persists brand colors and custom light/dark logos.
type AppearanceRepository interface {
	GetAppearance(ctx context.Context) (entities.Appearance, error)
	SetColors(ctx context.Context, lightPrimary, darkPrimary string) error
	SetLogo(ctx context.Context, mode, mime string, data []byte) error
	ClearLogo(ctx context.Context, mode string) error
	GetLogo(ctx context.Context, mode string) ([]byte, string, error)
}

// DeviceRepository persists paired mobile devices and one-time pairing grants.
type DeviceRepository interface {
	PrunePairings(ctx context.Context, cutoffUnix int64) error
	CountPendingPairings(ctx context.Context, nowUnix int64) (int, error)
	CreatePairing(ctx context.Context, id, codeHash string, createdAt, expiresAt int64) error
	FindPairingByID(ctx context.Context, id string) (entities.DevicePairing, error)
	FindPendingPairingByHash(ctx context.Context, codeHash string, nowUnix int64) (string, error)
	ConsumePairing(ctx context.Context, pairingID, deviceID string, consumedAt, nowUnix int64) (bool, error)
	CancelPairing(ctx context.Context, id string) (deleted bool, existed bool, err error)
	InsertDevice(ctx context.Context, dev entities.ConnectedDevice, tokenHash string, createdAtUnix int64) (entities.ConnectedDevice, error)
	FindDeviceByTokenHash(ctx context.Context, tokenHash string) (entities.ConnectedDevice, error)
	FindDeviceByID(ctx context.Context, id string) (entities.ConnectedDevice, error)
	TouchDeviceLastSeen(ctx context.Context, id string, nowUnix, staleBeforeUnix int64) error
	ListDevices(ctx context.Context) ([]entities.ConnectedDevice, error)
	RenameDevice(ctx context.Context, id, name string) (entities.ConnectedDevice, bool, error)
	DeleteDevice(ctx context.Context, id string) (bool, error)
	DeleteAllDevicesAndPairings(ctx context.Context) error
	DeletePendingPairings(ctx context.Context) error
	SetDevicePushToken(ctx context.Context, id string, env entities.PushEnv, token string, nowUnix int64) (bool, error)
	ClearDevicePushToken(ctx context.Context, id string, nowUnix int64) (bool, error)
	SetDevicePushStatus(ctx context.Context, id string, status entities.DevicePushStatus) error
}

// PushRepository persists relay settings, the server signing key, and the push outbox.
type PushRepository interface {
	GetSettings(ctx context.Context) (entities.PushSettings, error)
	SetInstanceID(ctx context.Context, instanceID string) error
	SetSignKey(ctx context.Context, encrypted string) error
	SetRelayKey(ctx context.Context, encrypted, prefix string) error
	ClearRelayKey(ctx context.Context) error
	SaveCheck(ctx context.Context, check entities.RelayCheck) error
	Enqueue(ctx context.Context, item entities.PushOutboxItem) (bool, error)
	Due(ctx context.Context, nowUnix int64, limit int) ([]entities.PushOutboxItem, error)
	// NextAttempt is the earliest next attempt in the outbox; false when it is empty.
	NextAttempt(ctx context.Context) (int64, bool, error)
	Delete(ctx context.Context, ids []int64) error
	Reschedule(ctx context.Context, id int64, nextAttemptAt int64, attempts int) error
	DeleteOlderThan(ctx context.Context, createdBeforeUnix int64) error
	DeleteAll(ctx context.Context) error
}

// RelayConfig addresses the push relay for one call.
type RelayConfig struct {
	URL        string
	Key        string
	InstanceID string
}

// PushGateway calls the opt-in push relay. It is the only outbound network port.
type PushGateway interface {
	Ping(ctx context.Context, cfg RelayConfig) (entities.RelayPingResult, error)
	Push(ctx context.Context, cfg RelayConfig, req entities.RelayPushRequest) (entities.RelayPushResult, error)
}

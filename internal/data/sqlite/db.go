package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"sync"

	"github.com/micazi/tickify-os/internal/core/logging"
	sqliteDriver "modernc.org/sqlite"
)

func init() {
	if err := sqliteDriver.RegisterDeterministicScalarFunction("unicode_lower", 1, func(_ *sqliteDriver.FunctionContext, args []driver.Value) (driver.Value, error) {
		if len(args) == 0 || args[0] == nil {
			return nil, nil
		}
		switch v := args[0].(type) {
		case string:
			return strings.ToLower(v), nil
		case []byte:
			return strings.ToLower(string(v)), nil
		default:
			return strings.ToLower(fmt.Sprint(v)), nil
		}
	}); err != nil {
		panic(fmt.Sprintf("register unicode_lower sqlite function: %v", err))
	}
}

// Store owns the local SQLite database handle, schema initialization, and transaction serialization.
type Store struct {
	db          *sql.DB
	mu          sync.Mutex
	readOptions *sql.TxOptions
}

// New wraps an already-opened *sql.DB in a Store.
func New(db *sql.DB) *Store {
	return &Store{
		db:          db,
		readOptions: &sql.TxOptions{ReadOnly: true},
	}
}

// Open opens tickify.db inside dataDir, validates user_version, and initializes fresh databases.
func Open(dataDir string) (*Store, error) {
	return OpenWithLogger(dataDir, nil)
}

// OpenWithLogger opens tickify.db inside dataDir, applies any pending forward-only
// migrations, validates schema compatibility, and emits structured persistence events to logger.
func OpenWithLogger(dataDir string, logger *logging.Logger) (*Store, error) {
	if logger == nil {
		logger = logging.NewNop()
	}
	migrations, err := defaultMigrations()
	if err != nil {
		logger.Error(logging.CategoryPersistence, "failed to load embedded sqlite migrations", slog.Any("error", err))
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dataDir, "tickify.db"))
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{}
	q.Set("_busy_timeout", "5000")
	q.Set("_foreign_keys", "1")
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", "FULL")
	u.RawQuery = q.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		logger.Error(logging.CategoryPersistence, "failed to open sqlite database", slog.Any("error", err))
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(context.Background(), db, migrations, logger, true); err != nil {
		_ = db.Close()
		return nil, err
	}
	return New(db), nil
}

// InitSchema initializes the SQLite schema on an empty database using embedded migrations.
func InitSchema(ctx context.Context, db *sql.DB) error {
	migrations, err := defaultMigrations()
	if err != nil {
		return fmt.Errorf("initialize Tickify tables: %w", err)
	}
	return migrate(ctx, db, migrations, nil, false)
}

// DB exposes the underlying *sql.DB.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the underlying SQLite database.
func (s *Store) Close() error { return s.db.Close() }

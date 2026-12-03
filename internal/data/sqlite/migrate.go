package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/micazi/tickify-os/internal/core/logging"
)

//go:embed migrations/*.sql
var embeddedMigrationsFS embed.FS

const schemaMigrationsTableSQL = `CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at TEXT NOT NULL
)`

// Migration defines a single forward-only SQLite schema migration step.
type Migration struct {
	Version            int
	Name               string
	SQL                string
	Run                func(ctx context.Context, tx queryer) error
	DisableForeignKeys bool
}

func defaultMigrations() ([]Migration, error) {
	sub, err := fs.Sub(embeddedMigrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}
	return loadEmbeddedMigrations(sub)
}

func loadEmbeddedMigrations(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations directory: %w", err)
	}
	migrations := make([]Migration, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		base := strings.TrimSuffix(name, ".sql")
		verPart, slugPart, ok := strings.Cut(base, "_")
		if !ok || verPart == "" || strings.TrimSpace(slugPart) == "" {
			return nil, fmt.Errorf("invalid migration filename %q: expected <version>_<name>.sql", name)
		}
		version, err := strconv.Atoi(verPart)
		if err != nil || version < 1 {
			return nil, fmt.Errorf("invalid migration version in %q", name)
		}
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", name, err)
		}
		migrations = append(migrations, Migration{
			Version: version,
			Name:    slugPart,
			SQL:     string(raw),
		})
	}
	slices.SortFunc(migrations, func(a, b Migration) int {
		if a.Version != b.Version {
			return a.Version - b.Version
		}
		return strings.Compare(a.Name, b.Name)
	})
	if err := validateMigrations(migrations); err != nil {
		return nil, err
	}
	return migrations, nil
}

func validateMigrations(migrations []Migration) error {
	if len(migrations) == 0 {
		return fmt.Errorf("at least one migration is required")
	}
	for i, m := range migrations {
		wantVersion := i + 1
		if m.Version != wantVersion {
			return fmt.Errorf("migration versions must be contiguous starting at 1: got %d, want %d", m.Version, wantVersion)
		}
		if strings.TrimSpace(m.Name) == "" {
			return fmt.Errorf("migration v%d name is required", m.Version)
		}
		if !hasSQLStatement(m.SQL) && m.Run == nil {
			return fmt.Errorf("migration v%d (%s) has neither SQL nor Run hook", m.Version, m.Name)
		}
	}
	return nil
}

func migrate(ctx context.Context, db *sql.DB, migrations []Migration, logger *logging.Logger, requireForeignKeys bool) error {
	if logger == nil {
		logger = logging.NewNop()
	}
	if err := validateMigrations(migrations); err != nil {
		return err
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		logger.Error(logging.CategoryPersistence, "failed to acquire sqlite connection for migration", slog.Any("error", err))
		return err
	}
	defer conn.Close()

	var current, tableCount int
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&current); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to read sqlite user_version", slog.Any("error", err))
		return err
	}
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&tableCount); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to inspect sqlite schema", slog.Any("error", err))
		return err
	}

	var migrationsTableExists int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&migrationsTableExists); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to check schema_migrations table", slog.Any("error", err))
		return err
	}
	hasMigrationsTable := migrationsTableExists > 0
	latest := migrations[len(migrations)-1].Version

	switch {
	case current < 0:
		err := fmt.Errorf("invalid database schema version %d; stop Tickify and reset its local tickify.db", current)
		logger.Error(logging.CategoryPersistence, "invalid sqlite schema version", slog.Int("user_version", current))
		return err
	case current == 0 && tableCount > 0:
		err := fmt.Errorf("database schema is incompatible; stop Tickify and reset its local tickify.db")
		logger.Error(logging.CategoryPersistence, "unversioned legacy sqlite database rejected", slog.Int("user_version", current), slog.Int("table_count", tableCount))
		return err
	case current > 0 && tableCount == 0:
		err := fmt.Errorf("corrupted database: user_version is %d but no tables exist", current)
		logger.Error(logging.CategoryPersistence, "corrupted empty versioned sqlite database rejected", slog.Int("user_version", current))
		return err
	case current > latest:
		err := fmt.Errorf("database schema version %d is newer than supported version %d; upgrade Tickify before opening this database", current, latest)
		logger.Error(logging.CategoryPersistence, "unsupported newer sqlite schema version rejected", slog.Int("user_version", current), slog.Int("supported_version", latest))
		return err
	}

	if hasMigrationsTable {
		var recorded int
		if err := conn.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&recorded); err != nil {
			logger.Error(logging.CategoryPersistence, "failed to read schema_migrations version", slog.Any("error", err))
			return err
		}
		if recorded != current {
			err := fmt.Errorf("database metadata mismatch: user_version=%d does not match schema_migrations=%d", current, recorded)
			logger.Error(logging.CategoryPersistence, "sqlite schema metadata mismatch", slog.Int("user_version", current), slog.Int("recorded_version", recorded))
			return err
		}
	} else if current > 0 {
		if err := adoptExistingSchema(ctx, conn, migrations[:current], logger); err != nil {
			return err
		}
	}

	if current == latest {
		logger.Debug(logging.CategoryPersistence, "database schema up to date", slog.Int("current_version", current), slog.Int("target_version", latest))
		if requireForeignKeys {
			return verifyForeignKeysEnabled(ctx, conn, logger)
		}
		return nil
	}

	pending := migrations[current:]
	logger.Info(logging.CategoryPersistence, "starting database migrations",
		slog.Int("from_version", current),
		slog.Int("target_version", latest),
		slog.Int("pending_count", len(pending)),
	)
	for _, m := range pending {
		if err := applyMigration(ctx, conn, m, logger); err != nil {
			return err
		}
	}
	logger.Info(logging.CategoryPersistence, "database migrations completed",
		slog.Int("from_version", current),
		slog.Int("current_version", latest),
		slog.Int("applied_count", len(pending)),
	)
	if requireForeignKeys {
		return verifyForeignKeysEnabled(ctx, conn, logger)
	}
	return nil
}

func adoptExistingSchema(ctx context.Context, conn *sql.Conn, applied []Migration, logger *logging.Logger) error {
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to begin schema adoption transaction", slog.Any("error", err))
		return err
	}
	committed := false
	defer func() {
		if !committed {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			_, _ = conn.ExecContext(rbCtx, `ROLLBACK`)
		}
	}()

	if _, err := conn.ExecContext(ctx, schemaMigrationsTableSQL); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to create schema_migrations during adoption", slog.Any("error", err))
		return err
	}
	now := stamp(time.Now())
	for _, m := range applied {
		if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`, m.Version, m.Name, now); err != nil {
			logger.Error(logging.CategoryPersistence, "failed to record adopted migration", slog.Int("version", m.Version), slog.Any("error", err))
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to commit schema adoption", slog.Any("error", err))
		return err
	}
	committed = true
	logger.Info(logging.CategoryPersistence, "adopted existing database schema into migration tracking", slog.Int("current_version", applied[len(applied)-1].Version))
	return nil
}

func applyMigration(ctx context.Context, conn *sql.Conn, m Migration, logger *logging.Logger) (retErr error) {
	started := time.Now()
	if m.DisableForeignKeys {
		var priorFK int
		if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&priorFK); err != nil {
			return fmt.Errorf("migration v%d (%s): read foreign_keys pragma: %w", m.Version, m.Name, err)
		}
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return fmt.Errorf("migration v%d (%s): disable foreign_keys: %w", m.Version, m.Name, err)
		}
		defer func() {
			fkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			if _, err := conn.ExecContext(fkCtx, fmt.Sprintf(`PRAGMA foreign_keys = %d`, priorFK)); err != nil && retErr == nil {
				retErr = fmt.Errorf("migration v%d (%s): restore foreign_keys: %w", m.Version, m.Name, err)
			}
		}()
	}

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		logger.Error(logging.CategoryPersistence, "database migration failed",
			slog.Int("version", m.Version),
			slog.String("name", m.Name),
			slog.Int("previous_version", m.Version-1),
			slog.Any("error", err),
		)
		return fmt.Errorf("migration v%d (%s) failed (previous v%d): %w", m.Version, m.Name, m.Version-1, err)
	}

	committed := false
	defer func() {
		if !committed {
			rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
			defer cancel()
			_, _ = conn.ExecContext(rbCtx, `ROLLBACK`)
		}
	}()

	fail := func(err error) error {
		logger.Error(logging.CategoryPersistence, "database migration failed",
			slog.Int("version", m.Version),
			slog.String("name", m.Name),
			slog.Int("previous_version", m.Version-1),
			slog.Any("error", err),
		)
		return fmt.Errorf("migration v%d (%s) failed (previous v%d): %w", m.Version, m.Name, m.Version-1, err)
	}

	if _, err := conn.ExecContext(ctx, schemaMigrationsTableSQL); err != nil {
		return fail(err)
	}
	if hasSQLStatement(m.SQL) {
		if err := execStatements(ctx, conn, m.SQL); err != nil {
			return fail(err)
		}
	}
	if m.Run != nil {
		if err := m.Run(ctx, conn); err != nil {
			return fail(err)
		}
	}
	if m.DisableForeignKeys {
		if err := checkForeignKeys(ctx, conn); err != nil {
			return fail(err)
		}
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`, m.Version, m.Name, stamp(time.Now())); err != nil {
		return fail(err)
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, m.Version)); err != nil {
		return fail(err)
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return fail(err)
	}
	committed = true

	logger.Info(logging.CategoryPersistence, "applied database migration",
		slog.Int("version", m.Version),
		slog.String("name", m.Name),
		slog.Int64("duration_ms", time.Since(started).Milliseconds()),
	)
	return nil
}

func checkForeignKeys(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign key check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var rowid, fkid int64
		if scanErr := rows.Scan(&table, &rowid, &parent, &fkid); scanErr != nil {
			return fmt.Errorf("foreign key check violation detected")
		}
		return fmt.Errorf("foreign key check violation on table %q rowid=%d parent=%q", table, rowid, parent)
	}
	return rows.Err()
}

func verifyForeignKeysEnabled(ctx context.Context, conn *sql.Conn, logger *logging.Logger) error {
	var fk int
	if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		logger.Error(logging.CategoryPersistence, "failed to verify sqlite foreign_keys pragma", slog.Any("error", err))
		return err
	}
	if fk != 1 {
		err := fmt.Errorf("sqlite foreign_keys pragma is disabled (%d), expected 1", fk)
		logger.Error(logging.CategoryPersistence, "sqlite foreign_keys pragma disabled", slog.Int("foreign_keys", fk))
		return err
	}
	return nil
}

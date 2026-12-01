package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"github.com/uptrace/bun/extra/bundebug"

	"github.com/gastonlarap-a11y/app-finance/backend/shared/config"
)

// driverName is the name modernc.org/sqlite registers its database/sql driver
// under (imported in fold.go).
const driverName = "sqlite"

// busyTimeoutMs is how long a statement waits for another connection's lock
// (a second app instance, an external sqlite3 shell) before failing with BUSY.
const busyTimeoutMs = 5000

// DSN builds the connection string for the SQLite file at path.
//
// The driver is modernc.org/sqlite (pure Go, every platform this app ships for:
// darwin/amd64, darwin/arm64, windows/amd64), which only honors
// `_pragma=name(value)` — the mattn-style `_foreign_keys=on` / `_journal=WAL`
// keys are silently ignored. The pragmas run on every new connection.
//
// The journal stays in SQLite's default DELETE mode on purpose: the DB folder
// may live in iCloud/Dropbox/OneDrive, and WAL's side files (-wal, -shm) synced
// out of step with the main file can corrupt it.
func DSN(path string) string {
	return fmt.Sprintf("%s?_pragma=busy_timeout(%d)&_pragma=foreign_keys(1)&_txlock=immediate", path, busyTimeoutMs)
}

// Open opens the SQLite file at path with the app's connection settings and
// verifies they took effect. It does not run migrations.
func Open(ctx context.Context, path string) (*bun.DB, error) {
	// Before the first connection: the driver hands its functions to new ones.
	if err := registerFold(); err != nil {
		return nil, fmt.Errorf("registering %s(): %w", FoldSQL, err)
	}
	// modernc's own registration ("sqlite"), not bun's sqliteshim: the shim
	// wraps a driver instance of its own, which never carries the functions
	// registered with modernc (fold).
	sqldb, err := sql.Open(driverName, DSN(path))
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	// SQLite: single writer. One connection also keeps every pragma above on
	// the connection that actually runs the queries.
	sqldb.SetMaxOpenConns(1)
	sqldb.SetMaxIdleConns(1)
	sqldb.SetConnMaxLifetime(0)

	bdb := bun.NewDB(sqldb, sqlitedialect.New())
	if err := verifyPragmas(ctx, bdb); err != nil {
		return nil, errors.Join(err, bdb.Close())
	}
	return bdb, nil
}

// verifyPragmas fails when the driver ignored the DSN pragmas, so a driver
// swap can never again silently turn referential integrity off.
func verifyPragmas(ctx context.Context, bdb *bun.DB) error {
	var fk int
	if err := bdb.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		return fmt.Errorf("reading foreign_keys pragma: %w", err)
	}
	if fk != 1 {
		return fmt.Errorf("foreign keys are off (PRAGMA foreign_keys = %d): the SQLite driver ignored the DSN", fk)
	}
	return nil
}

// Exists reports whether the SQLite file at path is already there. main.go
// checks it before connecting: opening a missing path creates an empty DB.
func Exists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular()
}

// Connect opens the app's database at cfg.DBPath (creating its folder) and
// configures bun. Only main.go calls it: a failure is shown to the user there.
func Connect(ctx context.Context, cfg *config.Config) (*bun.DB, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath()), 0o755); err != nil {
		return nil, fmt.Errorf("creating the data folder: %w", err)
	}
	bdb, err := Open(ctx, cfg.DBPath())
	if err != nil {
		return nil, err
	}
	if cfg.LogLevel == "debug" {
		// A copy that shares the same *sql.DB, so closing either closes both.
		bdb = bdb.WithQueryHook(bundebug.NewQueryHook(bundebug.WithVerbose(true)))
	}
	return bdb, nil
}

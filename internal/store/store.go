// Package store keeps the server's state in one SQLite file: each Platform's
// session state and the dead-session flag of each Account.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

// DB is the server database. It is safe for concurrent use.
type DB struct {
	db *sql.DB

	// sharedPath is empty unless OpenShared opened the database.
	sharedPath string
	mu         sync.Mutex
	locks      map[string]*sql.DB
}

// Open opens the database at path, creating the file with mode 0600 when it
// does not exist, and applies the pending migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	// SQLite creates the -wal and -shm files with the mode of the database
	// file, so creating it 0600 first keeps all three owner-only.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("store: create %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("store: create %s: %w", path, err)
	}
	// A file that already exists keeps its mode on open, so tighten it and
	// any -wal and -shm left by an earlier process.
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("store: chmod %s: %w", p, err)
		}
	}
	// Two processes can start on a new file at once: an immediate transaction
	// makes the second one wait before it reads the schema version.
	sqldb, err := sql.Open("sqlite", fileURI(path)+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	d := &DB{db: sqldb}
	if err := d.migrate(ctx); err != nil {
		sqldb.Close()
		return nil, err
	}
	return d, nil
}

// fileURI returns path as a SQLite URI filename without parameters.
func fileURI(path string) string {
	return "file:" + strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
}

// Close closes the database.
func (d *DB) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var err error
	if d.db != nil {
		err = d.db.Close()
	}
	for _, l := range d.locks {
		err = errors.Join(err, l.Close())
	}
	return err
}

// Ping checks that the database answers.
func (d *DB) Ping(ctx context.Context) error { return d.db.PingContext(ctx) }

func (d *DB) migrate(ctx context.Context) error {
	var current int
	if err := d.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("store: list migrations: %w", err)
	}
	for _, name := range files {
		prefix, _, _ := strings.Cut(path.Base(name), "_")
		version, err := strconv.Atoi(prefix)
		if err != nil {
			return fmt.Errorf("store: migration %s: no version prefix", name)
		}
		if version <= current {
			continue
		}
		body, err := migrations.ReadFile(name)
		if err != nil {
			return fmt.Errorf("store: read migration %s: %w", name, err)
		}
		if err := d.apply(ctx, version, string(body)); err != nil {
			return fmt.Errorf("store: apply migration %s: %w", name, err)
		}
		current = version
	}
	return nil
}

func (d *DB) apply(ctx context.Context, version int, body string) error {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if version <= current {
		return nil // another process applied it since migrate read the version
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		return err
	}
	// PRAGMA takes no bound parameters; version is an int parsed above.
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(version)); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkDead flags an Account as needing a new import. It reports whether the
// Account was alive before, so the caller can log the transition once.
func (d *DB) MarkDead(ctx context.Context, platform, name, reason string, at time.Time) (bool, error) {
	res, err := d.db.ExecContext(ctx, `
		INSERT INTO accounts (platform, name, dead_since, dead_reason) VALUES (?, ?, ?, ?)
		ON CONFLICT (platform, name) DO UPDATE
			SET dead_since = excluded.dead_since, dead_reason = excluded.dead_reason
			WHERE accounts.dead_since IS NULL`,
		platform, name, at.Unix(), reason)
	if err != nil {
		return false, fmt.Errorf("store: mark %s/%s dead: %w", platform, name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("store: mark %s/%s dead: %w", platform, name, err)
	}
	return n > 0, nil
}

// ClearDead removes the dead flag of an Account under any casing of its name,
// because a Platform that ignores case stores one Account per user.
func (d *DB) ClearDead(ctx context.Context, platform, name string) error {
	_, err := d.db.ExecContext(ctx,
		"DELETE FROM accounts WHERE platform = ? AND name = ? COLLATE NOCASE", platform, name)
	if err != nil {
		return fmt.Errorf("store: clear dead flag of %s/%s: %w", platform, name, err)
	}
	return nil
}

// DeadSince returns when an Account was marked dead, or the zero time when it
// is not dead.
func (d *DB) DeadSince(ctx context.Context, platform, name string) (time.Time, error) {
	var since int64
	err := d.db.QueryRowContext(ctx,
		"SELECT dead_since FROM accounts WHERE platform = ? AND name = ? AND dead_since IS NOT NULL",
		platform, name).Scan(&since)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("store: read dead flag of %s/%s: %w", platform, name, err)
	}
	return time.Unix(since, 0).UTC(), nil
}

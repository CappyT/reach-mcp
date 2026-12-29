package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrBusy marks an Exclusive that ended before it got the lock.
var ErrBusy = errors.New("store: in use by another call")

// StartLock is the Exclusive name for the start of a process.
const StartLock = "start"

// OpenShared is Open for a database that several processes use at once.
func OpenShared(ctx context.Context, path string) (*DB, error) {
	d := &DB{sharedPath: path, locks: make(map[string]*sql.DB)}
	// SQLite ignores the busy timeout while another process switches a new file
	// to WAL, so only one process opens the database at a time.
	err := d.Exclusive(ctx, StartLock, func() error {
		opened, err := Open(ctx, path)
		if err != nil {
			return err
		}
		d.db = opened.db
		return nil
	})
	if err != nil {
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

// Shared reports whether OpenShared opened the database.
func (d *DB) Shared() bool { return d.sharedPath != "" }

// Exclusive runs fn while no other Exclusive with the same name runs on the
// shared database, in this process or in another one. It waits for that until
// ctx is done, and fails with ErrBusy then.
//
// The lock is a write transaction on an empty SQLite file next to the
// database: it works on every OS, and the OS frees it when the process dies.
func (d *DB) Exclusive(ctx context.Context, name string, fn func() error) error {
	db, err := d.lock(name)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return lockError(ctx, name, err)
	}
	defer conn.Close()
	defer conn.ExecContext(context.WithoutCancel(ctx), "ROLLBACK")
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return lockError(ctx, name, err)
	}
	return fn()
}

func lockError(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %s: %w", ErrBusy, name, err)
	}
	return fmt.Errorf("store: lock %s: %w", name, err)
}

// lock returns the lock file of name. Its single connection makes the calls of
// this process wait for each other too.
func (d *DB) lock(name string) (*sql.DB, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if l := d.locks[name]; l != nil {
		return l, nil
	}
	// ctx ends the wait, so the busy timeout only has to be longer.
	l, err := sql.Open("sqlite", fileURI(d.sharedPath+"."+name+".lock")+"?_pragma=busy_timeout(3600000)")
	if err != nil {
		return nil, fmt.Errorf("store: lock %s: %w", name, err)
	}
	l.SetMaxOpenConns(1)
	d.locks[name] = l
	return l, nil
}

// Holds keeps the rate-limit holds of the Accounts of one Platform. It
// implements throttle.Holds.
type Holds struct {
	db       *DB
	platform string
}

// Holds returns the holds of platform. They do nothing unless the database is
// shared: a single process keeps its holds in memory.
func (d *DB) Holds(platform string) Holds { return Holds{db: d, platform: platform} }

// HoldUntil returns the end of the hold of account, or the zero time.
func (h Holds) HoldUntil(ctx context.Context, account string) (time.Time, error) {
	if !h.db.Shared() {
		return time.Time{}, nil
	}
	var ms int64
	err := h.db.db.QueryRowContext(ctx,
		"SELECT until_ms FROM holds WHERE platform = ? AND name = ?", h.platform, account).Scan(&ms)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("store: read hold of %s/%s: %w", h.platform, account, err)
	}
	return time.UnixMilli(ms), nil
}

// SaveHold stores the end of the hold of account.
func (h Holds) SaveHold(ctx context.Context, account string, until time.Time) error {
	if !h.db.Shared() {
		return nil
	}
	_, err := h.db.db.ExecContext(ctx, `
		INSERT INTO holds (platform, name, until_ms) VALUES (?, ?, ?)
		ON CONFLICT (platform, name) DO UPDATE SET until_ms = max(until_ms, excluded.until_ms)`,
		h.platform, account, until.UnixMilli())
	if err != nil {
		return fmt.Errorf("store: save hold of %s/%s: %w", h.platform, account, err)
	}
	return nil
}

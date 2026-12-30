package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// The states of a PendingWrite. Running is the time between the Approval and
// the answer of the Platform.
const (
	WritePending  = "pending"
	WriteRunning  = "running"
	WriteDone     = "done"
	WriteFailed   = "failed"
	WriteRejected = "rejected"
	WriteExpired  = "expired"
)

// keepWrites is how long the outcome of a PendingWrite stays readable after
// its expiry.
const keepWrites = 24 * time.Hour

// ErrNoWrite means that no PendingWrite matches, or that it no longer waits.
var ErrNoWrite = errors.New("store: no such pending write")

// PendingWrite is a Write action that waits for an Approval, or its outcome.
type PendingWrite struct {
	ID      string
	Client  string
	Tool    string
	Account string
	// Args and Summary are empty once the write no longer waits: they can hold
	// a private message.
	Args    string
	Summary string
	Status  string
	// Result is the JSON answer of a done write, or the error of a failed one.
	Result    string
	ExpiresAt time.Time
}

const writeColumns = "id, client, tool, account, args, summary, status, result, expires_at"

func scanWrite(row *sql.Row, now time.Time) (*PendingWrite, error) {
	var w PendingWrite
	var expires int64
	err := row.Scan(&w.ID, &w.Client, &w.Tool, &w.Account, &w.Args, &w.Summary, &w.Status, &w.Result, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoWrite
	}
	if err != nil {
		return nil, fmt.Errorf("store: read pending write: %w", err)
	}
	w.ExpiresAt = time.Unix(expires, 0).UTC()
	if w.Status == WritePending && !now.Before(w.ExpiresAt) {
		w.Status = WriteExpired
	}
	return &w, nil
}

// AddPendingWrite stores w under the hash of its approval token. When the same
// write of the same Client already waits, it stores nothing and returns that
// one. It also drops the writes that expired a day ago.
func (d *DB) AddPendingWrite(ctx context.Context, w PendingWrite, tokenHash []byte, now time.Time) (stored *PendingWrite, added bool, err error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("store: add pending write: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM pending_writes WHERE expires_at < ?", now.Add(-keepWrites).Unix()); err != nil {
		return nil, false, fmt.Errorf("store: drop old pending writes: %w", err)
	}
	same, err := scanWrite(tx.QueryRowContext(ctx, "SELECT "+writeColumns+` FROM pending_writes
		WHERE client = ? AND tool = ? AND account = ? AND args = ? AND status = ? AND expires_at > ?`,
		w.Client, w.Tool, w.Account, w.Args, WritePending, now.Unix()), now)
	if err == nil {
		return same, false, tx.Commit()
	}
	if !errors.Is(err, ErrNoWrite) {
		return nil, false, err
	}
	w.Status = WritePending
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pending_writes (id, token_hash, client, tool, account, args, summary, status, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, tokenHash, w.Client, w.Tool, w.Account, w.Args, w.Summary, w.Status, w.ExpiresAt.Unix()); err != nil {
		return nil, false, fmt.Errorf("store: add pending write: %w", err)
	}
	return &w, true, tx.Commit()
}

// DropPendingWrite removes a write that the Owner never heard of.
func (d *DB) DropPendingWrite(ctx context.Context, id string) error {
	if _, err := d.db.ExecContext(ctx, "DELETE FROM pending_writes WHERE id = ?", id); err != nil {
		return fmt.Errorf("store: drop pending write: %w", err)
	}
	return nil
}

// PendingWriteByToken returns the write of an approval token.
func (d *DB) PendingWriteByToken(ctx context.Context, tokenHash []byte, now time.Time) (*PendingWrite, error) {
	return scanWrite(d.db.QueryRowContext(ctx,
		"SELECT "+writeColumns+" FROM pending_writes WHERE token_hash = ?", tokenHash), now)
}

// PendingWriteOf returns the write id of client.
func (d *DB) PendingWriteOf(ctx context.Context, client, id string, now time.Time) (*PendingWrite, error) {
	return scanWrite(d.db.QueryRowContext(ctx,
		"SELECT "+writeColumns+" FROM pending_writes WHERE client = ? AND id = ?", client, id), now)
}

// ClaimPendingWrite moves the waiting write of an approval token to running and
// returns it. Only one caller can claim a write, and none after its expiry.
func (d *DB) ClaimPendingWrite(ctx context.Context, tokenHash []byte, now time.Time) (*PendingWrite, error) {
	return scanWrite(d.db.QueryRowContext(ctx, `
		UPDATE pending_writes SET status = ?
		WHERE token_hash = ? AND status = ? AND expires_at > ? RETURNING `+writeColumns,
		WriteRunning, tokenHash, WritePending, now.Unix()), now)
}

// FinishPendingWrite stores the outcome of a claimed write and removes its
// content.
func (d *DB) FinishPendingWrite(ctx context.Context, id, status, result string) error {
	_, err := d.db.ExecContext(ctx,
		"UPDATE pending_writes SET status = ?, result = ?, args = '', summary = '' WHERE id = ?", status, result, id)
	if err != nil {
		return fmt.Errorf("store: finish pending write: %w", err)
	}
	return nil
}

// FailRunningWrites gives result to every write that was running when the
// server stopped.
func (d *DB) FailRunningWrites(ctx context.Context, result string) error {
	_, err := d.db.ExecContext(ctx,
		"UPDATE pending_writes SET status = ?, result = ?, args = '', summary = '' WHERE status = ?",
		WriteFailed, result, WriteRunning)
	if err != nil {
		return fmt.Errorf("store: fail running writes: %w", err)
	}
	return nil
}

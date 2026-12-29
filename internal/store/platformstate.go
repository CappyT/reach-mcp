package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrNotSaved marks a failed save of a Platform's session state.
var ErrNotSaved = errors.New("store: session state not saved")

// PlatformState implements the store.Store of a Platform's client library on
// one row of platform_state, as JSON. S is the state type of that library.
type PlatformState[S any] struct {
	db       *DB
	platform string

	mu       sync.Mutex
	failedAt time.Time
	// last is the state as this process last loaded or saved it.
	last []byte
}

// NewPlatformState returns the session state store of a Platform.
func NewPlatformState[S any](db *DB, platform string) *PlatformState[S] {
	return &PlatformState[S]{db: db, platform: platform}
}

// Load implements store.Store. A missing row yields an empty state.
func (p *PlatformState[S]) Load(ctx context.Context) (*S, error) {
	var raw []byte
	err := p.db.db.QueryRowContext(ctx,
		"SELECT state FROM platform_state WHERE platform = ?", p.platform).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return new(S), nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: load %s state: %w", p.platform, err)
	}
	var state S
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("store: parse %s state: %w", p.platform, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = raw
	return &state, nil
}

// Changed reports whether another process saved the state after the last Load
// or Save of this one.
func (p *PlatformState[S]) Changed(ctx context.Context) (bool, error) {
	var raw []byte
	err := p.db.db.QueryRowContext(ctx,
		"SELECT state FROM platform_state WHERE platform = ?", p.platform).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("store: load %s state: %w", p.platform, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return !bytes.Equal(raw, p.last), nil
}

// Save implements store.Store. A failed save wraps ErrNotSaved and is
// remembered until the next successful save.
func (p *PlatformState[S]) Save(ctx context.Context, state *S) error {
	raw, err := p.save(ctx, state)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.failedAt = time.Now().UTC()
		return fmt.Errorf("%w: %s: %w", ErrNotSaved, p.platform, err)
	}
	p.failedAt = time.Time{}
	p.last = raw
	return nil
}

func (p *PlatformState[S]) save(ctx context.Context, state *S) ([]byte, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	_, err = p.db.db.ExecContext(ctx, `
		INSERT INTO platform_state (platform, state, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (platform) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at`,
		p.platform, raw, time.Now().Unix())
	return raw, err
}

// SaveFailedAt returns the time of the last failed save, or the zero time
// when the last save succeeded.
func (p *PlatformState[S]) SaveFailedAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failedAt
}

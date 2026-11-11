package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	rstore "github.com/CappyT/go-reddit/store"
)

// ErrNotSaved marks a failed save of a Platform's session state.
var ErrNotSaved = errors.New("store: session state not saved")

// PlatformState implements go-reddit's store.Store on one row of
// platform_state, as JSON.
type PlatformState struct {
	db       *DB
	platform string

	mu       sync.Mutex
	failedAt time.Time
}

// PlatformState returns the session state store of a Platform.
func (d *DB) PlatformState(platform string) *PlatformState {
	return &PlatformState{db: d, platform: platform}
}

// Load implements store.Store. A missing row yields an empty state.
func (p *PlatformState) Load(ctx context.Context) (*rstore.State, error) {
	var raw []byte
	err := p.db.db.QueryRowContext(ctx,
		"SELECT state FROM platform_state WHERE platform = ?", p.platform).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return &rstore.State{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: load %s state: %w", p.platform, err)
	}
	var state rstore.State
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("store: parse %s state: %w", p.platform, err)
	}
	return &state, nil
}

// Save implements store.Store. A failed save wraps ErrNotSaved and is
// remembered until the next successful save.
func (p *PlatformState) Save(ctx context.Context, state *rstore.State) error {
	err := p.save(ctx, state)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err != nil {
		p.failedAt = time.Now().UTC()
		return fmt.Errorf("%w: %s: %w", ErrNotSaved, p.platform, err)
	}
	p.failedAt = time.Time{}
	return nil
}

func (p *PlatformState) save(ctx context.Context, state *rstore.State) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = p.db.db.ExecContext(ctx, `
		INSERT INTO platform_state (platform, state, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (platform) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at`,
		p.platform, raw, time.Now().Unix())
	return err
}

// SaveFailedAt returns the time of the last failed save, or the zero time
// when the last save succeeded.
func (p *PlatformState) SaveFailedAt() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failedAt
}

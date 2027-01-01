// Package session tracks which Accounts of a Platform need a new cookie import
// or a new login.
package session

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// Status holds the dead mark and the import counter of the Accounts of one
// Platform. It is safe for concurrent use.
type Status struct {
	db       *store.DB
	platform string
	logger   *slog.Logger

	// mu covers the counter together with the mark, so that a rejection of the
	// replaced session cannot mark the new one.
	mu      sync.Mutex
	imports map[string]uint64
}

// New returns the Status of platform.
func New(db *store.DB, platform string, logger *slog.Logger) *Status {
	return &Status{db: db, platform: platform, logger: logger, imports: make(map[string]uint64)}
}

// DeadSince returns when account was marked, or the zero time for a live
// Account.
func (s *Status) DeadSince(ctx context.Context, account string) (time.Time, error) {
	since, err := s.db.DeadSince(ctx, s.platform, account)
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, s.platform+" dead flag lookup failed",
			slog.String("account", account), slog.String("error", err.Error()))
		return time.Time{}, &tools.Error{Code: tools.CodeInternal, Msg: "account state not readable", Err: err}
	}
	return since, nil
}

// Accounts returns the list entries of names. saveFailedAt is the time of the
// last failed save of the session state, or the zero time.
func (s *Status) Accounts(ctx context.Context, names []string, saveFailedAt time.Time) ([]server.Account, error) {
	var failed *time.Time
	if !saveFailedAt.IsZero() {
		failed = new(saveFailedAt)
	}
	var out []server.Account
	for _, name := range names {
		since, err := s.DeadSince(ctx, name)
		if err != nil {
			return nil, err
		}
		a := server.Account{Platform: s.platform, Name: name, SaveFailedAt: failed}
		if !since.IsZero() {
			a.DeadSince = new(since)
		}
		out = append(out, a)
	}
	return out, nil
}

// Generation returns the import count of account. A caller reads it before it
// resolves the session of a call, and passes it to Reject.
func (s *Status) Generation(account string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.imports[account]
}

// Imported records a good import of account and clears its mark.
func (s *Status) Imported(ctx context.Context, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.imports[account]++
	return s.db.ClearDead(ctx, s.platform, account)
}

// Reject marks account after the Platform rejected the session of a call that
// began at import generation gen. It logs the first mark with attrs. It marks
// nothing and returns true when a newer import replaced that session.
func (s *Status) Reject(ctx context.Context, account string, gen uint64, reason string, attrs ...slog.Attr) (replaced bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.imports[account] != gen {
		s.logger.LogAttrs(ctx, slog.LevelWarn, s.platform+" call rejected after a newer import",
			slog.String("account", account), slog.String("reason", reason))
		return true
	}
	changed, err := s.db.MarkDead(ctx, s.platform, account, reason, time.Now())
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, s.platform+" dead flag not saved",
			slog.String("account", account), slog.String("error", err.Error()))
	}
	if changed {
		remedy := "cookie import"
		if s.platform == "telegram" {
			remedy = "login"
		}
		s.logger.LogAttrs(ctx, slog.LevelError, s.platform+" account needs a new "+remedy,
			append([]slog.Attr{slog.String("account", account), slog.String("reason", reason)}, attrs...)...)
	}
	return false
}

// Package telegram is the Telegram adapter: it imports and lists Telegram
// Accounts, and serves the Telegram tools through go-telegram.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	tstore "github.com/CappyT/go-telegram/store"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform = "telegram"

	// maxRatePerMinute and maxBurst cap the config limits, which come from the
	// budget of Reddit. Telegram publishes no limit.
	maxRatePerMinute = 30
	maxBurst         = 10

	// minSecretLen keeps a short number out of the redactor, which would remove
	// it from every log line.
	minSecretLen = 8
)

// Sessions resolves Telegram Accounts to go-telegram Sessions. It throttles
// their traffic and stops it for an Account whose session Telegram refused.
type Sessions struct {
	client   *gotelegram.Client
	opts     []gotelegram.Option
	state    *store.PlatformState[tstore.State]
	status   *session.Status
	throttle *throttle.Throttle
	deadline time.Duration
	logger   *slog.Logger
	secret   func(...string)

	// using keeps an import out while calls run. An import of go-telegram ends the
	// calls in progress, and a write would then have an unknown outcome.
	using gate
}

// NewSessions builds the go-telegram client on the platform_state row of db.
// Every key and access hash that it loads or saves goes to secret, so that a
// redactor can remove them from logs. A nil clock selects the system clock.
// opts go to gotelegram.New after the store, the logger and the pace.
func NewSessions(db *store.DB, limits config.Limits, logger *slog.Logger, secret func(...string), clock throttle.Clock, opts ...gotelegram.Option) (*Sessions, error) {
	rate, burst := min(limits.RatePerMinute, maxRatePerMinute), min(limits.Burst, maxBurst)
	th, err := throttle.New(throttle.Config{
		RatePerMinute: rate,
		Burst:         burst,
		MaxWait:       limits.MaxWait,
		IsRateLimited: isRateLimited,
		WindowEnd:     windowEnd,
		Holds:         db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	s := &Sessions{
		// One call of the throttle can be several requests, so the same limits
		// also apply to the requests.
		opts: append([]gotelegram.Option{
			gotelegram.WithLogger(logger), gotelegram.WithPace(time.Minute/time.Duration(rate), burst),
		}, opts...),
		state:    store.NewPlatformState[tstore.State](db, platform),
		status:   session.New(db, platform, logger),
		throttle: th,
		deadline: limits.CallDeadline,
		logger:   logger,
		secret:   secret,
		using:    newGate(),
	}
	if err := s.connect(); err != nil {
		return nil, err
	}
	return s, nil
}

// connect builds the go-telegram client on the stored state. It sends nothing.
func (s *Sessions) connect() error {
	client, err := gotelegram.New(append([]gotelegram.Option{gotelegram.WithStore(&secretStore{Store: s.state, secret: s.addSecrets})}, s.opts...)...)
	if err != nil {
		return err
	}
	s.client = client
	return nil
}

// Reload takes over the state that another process saved. No other call on s
// may run at the same time.
func (s *Sessions) Reload(ctx context.Context) error {
	changed, err := s.state.Changed(ctx)
	if err != nil || !changed {
		return err
	}
	s.Close()
	return s.connect()
}

// Release ends the connections, so that another process can use the Accounts:
// Telegram revokes a session that two connections use at once. The next call
// connects again. No other call on s may run at the same time.
func (s *Sessions) Release() {
	for _, name := range s.client.Accounts() {
		if sess, err := s.client.Use(context.Background(), name); err == nil {
			sess.Disconnect()
		}
	}
}

// Close ends the connections for good.
func (s *Sessions) Close() {
	// Close of go-telegram never fails.
	_ = s.client.Close()
}

// session returns the Session of account and sends nothing to Telegram. A dead
// or unknown Account fails with needs_import.
func (s *Sessions) session(ctx context.Context, account string) (*gotelegram.Session, error) {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return nil, err
	}
	if !since.IsZero() {
		return nil, needsLogin(account, nil)
	}
	sess, err := s.client.Use(ctx, account)
	if errors.Is(err, gotelegram.ErrNoAccount) {
		return nil, tools.NeedsImport(fmt.Sprintf("telegram account %q is not logged in: the Owner runs \"reach-mcp account login telegram\"", account), err)
	}
	return sess, err
}

func needsLogin(account string, err error) error {
	return tools.NeedsImport(fmt.Sprintf("telegram account %q needs a new login: the Owner runs \"reach-mcp account login telegram\"", account), err)
}

// refused marks account after Telegram refused its session with err, and
// returns the error of the call. The caller holds using, so no import can
// replace the session at the same time.
func (s *Sessions) refused(ctx context.Context, account string, err error) error {
	s.status.Reject(ctx, account, s.status.Generation(account), "session_expired", slog.String("error", err.Error()))
	return needsLogin(account, err)
}

// isRateLimited is the throttle hook: Telegram asks the Account for a pause. The
// slow mode of a chat does not concern the other chats.
func isRateLimited(err error) bool {
	wait, ok := errors.AsType[*gotelegram.FloodWaitError](err)
	return ok && !wait.SlowMode
}

func windowEnd(now time.Time, err error) time.Time {
	wait, _ := errors.AsType[*gotelegram.FloodWaitError](err)
	return now.Add(wait.Wait)
}

// addSecrets passes values to the redactor.
func (s *Sessions) addSecrets(values ...string) {
	s.secret(slices.DeleteFunc(values, func(v string) bool { return len(v) < minSecretLen })...)
}

// secretStore passes every secret of a State to secret before it reaches the
// database or go-telegram.
type secretStore struct {
	tstore.Store
	secret func(...string)
}

func (s *secretStore) Load(ctx context.Context) (*tstore.State, error) {
	st, err := s.Store.Load(ctx)
	s.register(st)
	return st, err
}

func (s *secretStore) Save(ctx context.Context, st *tstore.State) error {
	s.register(st)
	return s.Store.Save(ctx, st)
}

func (s *secretStore) register(st *tstore.State) {
	if st == nil {
		return
	}
	var values []string
	for _, a := range st.Accounts {
		values = append(values, a.Secrets()...)
	}
	s.secret(values...)
}

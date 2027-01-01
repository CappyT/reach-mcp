// Package youtube is the YouTube adapter: it imports and lists YouTube
// Accounts, and serves the YouTube tools through go-youtube. The public tools
// run as the anonymous Account and never use a session of the Owner.
package youtube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	goyoutube "github.com/CappyT/go-youtube"
	ystore "github.com/CappyT/go-youtube/store"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform = "youtube"

	// maxRatePerMinute and maxBurst cap the config limits for an Account of the
	// Owner. YouTube publishes no limit for its web client.
	maxRatePerMinute = 30
	maxBurst         = 10

	// ownerHold and anonymousHold are the holds after a refusal without
	// Retry-After. The anonymous Account has no session that can suffer.
	ownerHold     = time.Hour
	anonymousHold = time.Minute

	// minSecretLen keeps short values such as a flag or a language out of the
	// redactor, which would remove them from every log line.
	minSecretLen = 8
)

// Sessions resolves YouTube Accounts to go-youtube Sessions. It throttles their
// traffic and stops it for an Account whose session YouTube refused.
type Sessions struct {
	client *goyoutube.Client
	opts   []goyoutube.Option
	state  *store.PlatformState[ystore.State]
	status *session.Status
	// throttle holds the Accounts of the Owner, and anonymous the anonymous one.
	throttle  *throttle.Throttle
	anonymous *throttle.Throttle
	deadline  time.Duration
	logger    *slog.Logger
	secret    func(...string)

	// mu covers cache together with every save of an Account, so that a call
	// that began before an import cannot save over the new cookies.
	mu    sync.Mutex
	cache map[string]*cachedSession
}

// cachedSession is the one Session of an Account, with the cookies of its last
// save. go-youtube keeps a rotated cookie in the Session only.
type cachedSession struct {
	*goyoutube.Session
	cookies map[string]string
}

func newCachedSession(sess *goyoutube.Session) *cachedSession {
	return &cachedSession{Session: sess, cookies: sess.Cookies()}
}

// NewSessions builds the go-youtube client on the platform_state row of db.
// Every cookie that it loads or saves goes to secret, so that a redactor can
// remove it from logs. A nil clock selects the system clock. opts go to
// goyoutube.New after the store.
func NewSessions(db *store.DB, limits config.Limits, logger *slog.Logger, secret func(...string), clock throttle.Clock, opts ...goyoutube.Option) (*Sessions, error) {
	owner, err := throttle.New(throttle.Config{
		RatePerMinute: min(limits.RatePerMinute, maxRatePerMinute),
		Burst:         min(limits.Burst, maxBurst),
		MaxWait:       limits.MaxWait,
		IsRateLimited: isRateLimited,
		WindowEnd:     holdEnd(ownerHold),
		Holds:         db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	anonymous, err := throttle.New(throttle.Config{
		RatePerMinute: limits.RatePerMinute,
		Burst:         limits.Burst,
		MaxWait:       limits.MaxWait,
		IsRateLimited: isBlocked,
		WindowEnd:     holdEnd(anonymousHold),
		Holds:         db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	s := &Sessions{
		opts:      opts,
		state:     store.NewPlatformState[ystore.State](db, platform),
		status:    session.New(db, platform, logger),
		throttle:  owner,
		anonymous: anonymous,
		deadline:  limits.CallDeadline,
		logger:    logger,
		secret:    secret,
	}
	if err := s.connect(); err != nil {
		return nil, err
	}
	return s, nil
}

// connect builds the go-youtube client on the stored state and drops the
// Sessions of the previous one.
func (s *Sessions) connect() error {
	client, err := goyoutube.New(append([]goyoutube.Option{
		goyoutube.WithStore(secretStore{Store: s.state, secret: s.addSecrets}),
	}, s.opts...)...)
	if err != nil {
		return err
	}
	s.client, s.cache = client, make(map[string]*cachedSession)
	return nil
}

// Reload takes over the state that another process saved. No other call on s
// may run at the same time.
func (s *Sessions) Reload(ctx context.Context) error {
	changed, err := s.state.Changed(ctx)
	if err != nil || !changed {
		return err
	}
	return s.connect()
}

// session returns the Session of account and sends nothing to YouTube. A dead
// or unknown Account fails with needs_import.
func (s *Sessions) session(ctx context.Context, account string) (*goyoutube.Session, error) {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return nil, err
	}
	if !since.IsZero() {
		return nil, tools.NeedsImport(fmt.Sprintf("youtube account %q needs a new cookie import", account), nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cache[account]; c != nil {
		return c.Session, nil
	}
	sess, err := s.client.Use(account)
	if err != nil {
		return nil, tools.NeedsImport(fmt.Sprintf("youtube account %q is not imported", account), err)
	}
	s.cache[account] = newCachedSession(sess)
	return sess, nil
}

// saveRotation stores the cookies that YouTube rotated during a call with sess.
// It saves nothing when an import replaced sess.
func (s *Sessions) saveRotation(ctx context.Context, account string, sess *goyoutube.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.cache[account]
	if last == nil || last.Session != sess {
		return
	}
	now := newCachedSession(sess)
	if maps.Equal(now.cookies, last.cookies) {
		return
	}
	// The rotation is lost if the deadline of the call stops the save.
	if err := sess.Save(context.WithoutCancel(ctx)); err != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, "youtube session not saved",
			slog.String("account", account), slog.String("error", err.Error()))
		return
	}
	s.cache[account] = now
}

// refused marks account after YouTube refused its session with err, and returns
// the error of the call. gen is the import generation that the call began at.
func (s *Sessions) refused(ctx context.Context, account string, gen uint64, err error) error {
	reason := deadReason(err)
	if s.status.Reject(ctx, account, gen, reason, slog.Int("status", httpStatus(err))) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "youtube session replaced during the call; retry", Err: err}
	}
	if reason == reasonChallenge {
		return tools.NeedsImport(fmt.Sprintf("youtube asks for a verification of account %q: the Owner completes it in a browser and imports the cookies again", account), err)
	}
	return tools.NeedsImport(fmt.Sprintf("youtube account %q needs a new cookie import", account), err)
}

const (
	reasonExpired   = "session_expired"
	reasonChallenge = "challenge"
)

// deadReason names why YouTube refused the session, or returns "".
func deadReason(err error) string {
	switch {
	case errors.Is(err, goyoutube.ErrUnconfirmed):
		return ""
	case errors.Is(err, goyoutube.ErrChallenge):
		return reasonChallenge
	case errors.Is(err, goyoutube.ErrSessionExpired):
		return reasonExpired
	}
	return ""
}

// isRateLimited is the throttle hook for an Account of the Owner. A block of the
// address says nothing about its session. A hold would hide that a write is
// unconfirmed, and a retry after the hold would repeat it.
func isRateLimited(err error) bool {
	limited := errors.Is(err, goyoutube.ErrRateLimited) || errors.Is(err, goyoutube.ErrAddressBlocked)
	return limited && !errors.Is(err, goyoutube.ErrUnconfirmed)
}

// isBlocked is the throttle hook for the anonymous Account, where a bot check
// concerns the address of the server.
func isBlocked(err error) bool {
	return errors.Is(err, goyoutube.ErrRateLimited) || errors.Is(err, goyoutube.ErrAddressBlocked) || errors.Is(err, goyoutube.ErrChallenge)
}

// holdEnd returns the throttle hook that ends the hold after a refusal.
func holdEnd(standard time.Duration) func(time.Time, error) time.Time {
	return func(now time.Time, err error) time.Time {
		var retryAfter time.Duration
		if e, ok := errors.AsType[*goyoutube.Error](err); ok {
			retryAfter = e.RetryAfter
		}
		return now.Add(cmp.Or(retryAfter, standard))
	}
}

// httpStatus returns the HTTP status of a failed call, or 0.
func httpStatus(err error) int {
	if e, ok := errors.AsType[*goyoutube.Error](err); ok {
		return e.StatusCode
	}
	return 0
}

// addSecrets passes values to the redactor.
func (s *Sessions) addSecrets(values ...string) {
	s.secret(slices.DeleteFunc(values, func(v string) bool { return len(v) < minSecretLen })...)
}

// secretStore passes every cookie of a State to secret before it reaches the
// database or go-youtube.
type secretStore struct {
	ystore.Store
	secret func(...string)
}

func (s secretStore) Load(ctx context.Context) (*ystore.State, error) {
	st, err := s.Store.Load(ctx)
	if err != nil || st.Version == 0 {
		// go-youtube expects nil for a store without a state.
		return nil, err
	}
	s.register(st)
	return st, nil
}

func (s secretStore) Save(ctx context.Context, st *ystore.State) error {
	s.register(st)
	return s.Store.Save(ctx, st)
}

func (s secretStore) register(st *ystore.State) {
	for _, a := range st.Accounts {
		s.secret(slices.Collect(maps.Values(a.Cookies))...)
	}
}

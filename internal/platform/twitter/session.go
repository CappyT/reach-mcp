// Package twitter is the X (Twitter) adapter: it imports and lists X Accounts,
// and serves the X tools through go-twitter.
package twitter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/api"
	xstore "github.com/CappyT/go-twitter/store"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform = "x"

	// maxRatePerMinute and maxBurst cap the config limits. X allows 50 calls in
	// 15 minutes for most timelines.
	maxRatePerMinute = 30
	maxBurst         = 10

	// standardHold is the hold after a refusal without a reset time.
	standardHold = time.Hour

	// minSecretLen keeps short values such as a flag or a language out of the
	// redactor, which would remove them from every log line.
	minSecretLen = 8
)

// Sessions resolves X Accounts to go-twitter Sessions. It throttles their
// traffic and stops it for an Account whose session X refused.
type Sessions struct {
	client   *gotwitter.Client
	opts     []gotwitter.Option
	state    *store.PlatformState[xstore.State]
	status   *session.Status
	throttle *throttle.Throttle
	deadline time.Duration
	logger   *slog.Logger
	secret   func(...string)

	// mu covers cache together with every save of an Account, so that a call
	// that began before an import cannot save over the new cookies.
	mu    sync.Mutex
	cache map[string]*cachedSession
}

// cachedSession is the one Session of an Account, with the cookies and the handle
// of its last save. go-twitter keeps a rotated cookie, a new handle and the
// signing key in the Session only.
type cachedSession struct {
	*gotwitter.Session
	cookies map[string]string
	handle  string
}

func newCachedSession(sess *gotwitter.Session) *cachedSession {
	return &cachedSession{Session: sess, cookies: sess.Cookies(), handle: sess.Handle()}
}

// NewSessions builds the go-twitter client on the platform_state row of db.
// Every cookie that it loads or saves goes to secret, so that a redactor can
// remove it from logs. A nil clock selects the system clock. opts go to
// gotwitter.New after the store.
//
// The User-Agent stays the one of go-twitter. It names the Chrome whose TLS
// hello the library sends, and the one of another browser would contradict it.
func NewSessions(db *store.DB, limits config.Limits, logger *slog.Logger, secret func(...string), clock throttle.Clock, opts ...gotwitter.Option) (*Sessions, error) {
	th, err := throttle.New(throttle.Config{
		RatePerMinute: min(limits.RatePerMinute, maxRatePerMinute),
		Burst:         min(limits.Burst, maxBurst),
		MaxWait:       limits.MaxWait,
		IsRateLimited: isRateLimited,
		WindowEnd:     holdEnd,
		Holds:         db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	s := &Sessions{
		opts:     opts,
		state:    store.NewPlatformState[xstore.State](db, platform),
		status:   session.New(db, platform, logger),
		throttle: th,
		deadline: limits.CallDeadline,
		logger:   logger,
		secret:   secret,
	}
	if err := s.connect(); err != nil {
		return nil, err
	}
	return s, nil
}

// connect builds the go-twitter client on the stored state and drops the
// Sessions of the previous one.
func (s *Sessions) connect() error {
	client, err := gotwitter.New(append([]gotwitter.Option{
		gotwitter.WithStore(secretStore{Store: s.state, secret: s.addSecrets}),
		gotwitter.WithLogger(s.logger),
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

// session returns the Session of account and sends nothing to X. A dead or
// unknown Account fails with needs_import.
func (s *Sessions) session(ctx context.Context, account string) (*gotwitter.Session, error) {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return nil, err
	}
	if !since.IsZero() {
		return nil, tools.NeedsImport(fmt.Sprintf("x account %q needs a new cookie import", account), nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cache[account]; c != nil {
		return c.Session, nil
	}
	sess, err := s.client.Use(ctx, account)
	if err != nil {
		return nil, tools.NeedsImport(fmt.Sprintf("x account %q is not imported", account), err)
	}
	s.cache[account] = newCachedSession(sess)
	return sess, nil
}

// saveRotation stores the cookies that X rotated and the handle that it changed
// during a call with sess. It saves nothing when an import replaced sess.
func (s *Sessions) saveRotation(ctx context.Context, account string, sess *gotwitter.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.cache[account]
	if last == nil || last.Session != sess {
		return
	}
	now := newCachedSession(sess)
	if maps.Equal(now.cookies, last.cookies) && now.handle == last.handle {
		return
	}
	// The rotation is lost if the deadline of the call stops the save.
	if err := sess.Save(context.WithoutCancel(ctx)); err != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, "x session not saved",
			slog.String("account", account), slog.String("error", err.Error()))
		return
	}
	s.cache[account] = now
}

// refused marks account after X refused its session with err, and returns the
// error of the call. gen is the import generation that the call began at.
func (s *Sessions) refused(ctx context.Context, account string, gen uint64, err error) error {
	reason := deadReason(err)
	if s.status.Reject(ctx, account, gen, reason, slog.Int("status", httpStatus(err))) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "x session replaced during the call; retry", Err: err}
	}
	if todo := ownerSteps[reason]; todo != "" {
		return tools.NeedsImport(fmt.Sprintf("x account %q: %s", account, todo), err)
	}
	return tools.NeedsImport(fmt.Sprintf("x account %q needs a new cookie import", account), err)
}

const (
	reasonExpired   = "session_expired"
	reasonLocked    = "locked"
	reasonSuspended = "suspended"
)

// ownerSteps tells what the Owner does on x.com before the next import.
var ownerSteps = map[string]string{
	reasonLocked:    "X locked it until a verification: the Owner completes it at https://x.com/account/access and imports the cookies again",
	reasonSuspended: "X suspended it: the Owner logs in on https://x.com, follows the notice or appeals there, and imports the cookies again once the account is back",
}

// deadReason names why X refused the session, or returns "".
func deadReason(err error) string {
	switch {
	case errors.Is(err, api.ErrLocked):
		return reasonLocked
	case errors.Is(err, api.ErrSuspended):
		return reasonSuspended
	case errors.Is(err, api.ErrLoginRequired):
		return reasonExpired
	}
	return ""
}

func isRateLimited(err error) bool {
	return errors.Is(err, api.ErrRateLimited) || errors.Is(err, api.ErrAutomated)
}

// holdEnd ends the hold at the reset time of the answer.
func holdEnd(now time.Time, err error) time.Time {
	if e, ok := errors.AsType[*api.Error](err); ok && e.Reset.After(now) {
		return e.Reset
	}
	return now.Add(standardHold)
}

// httpStatus returns the HTTP status of a refused call, or 0.
func httpStatus(err error) int {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.StatusCode
	}
	return 0
}

// failedStatus is httpStatus without the 200 that GraphQL sends with an error.
func failedStatus(err error) int {
	if status := httpStatus(err); status != http.StatusOK {
		return status
	}
	return 0
}

// addSecrets passes values to the redactor.
func (s *Sessions) addSecrets(values ...string) {
	s.secret(slices.DeleteFunc(values, func(v string) bool { return len(v) < minSecretLen })...)
}

// secretStore passes every cookie of a State to secret before it reaches the
// database or go-twitter.
type secretStore struct {
	xstore.Store
	secret func(...string)
}

func (s secretStore) Load(ctx context.Context) (*xstore.State, error) {
	st, err := s.Store.Load(ctx)
	if err != nil {
		return nil, err
	}
	s.register(st)
	return st, nil
}

func (s secretStore) Save(ctx context.Context, st *xstore.State) error {
	s.register(st)
	return s.Store.Save(ctx, st)
}

func (s secretStore) register(st *xstore.State) {
	for _, a := range st.Accounts {
		s.secret(slices.Collect(maps.Values(a.Cookies))...)
	}
}

// Package linkedin is the LinkedIn adapter: it imports and lists LinkedIn
// Accounts, and serves the LinkedIn tools through go-linkedin.
package linkedin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	golinkedin "github.com/CappyT/go-linkedin"
	lstore "github.com/CappyT/go-linkedin/store"
	"github.com/CappyT/go-linkedin/transport"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform = "linkedin"

	// maxRatePerMinute and maxBurst cap the config limits, which come from the
	// budget of Reddit. LinkedIn publishes no limit.
	maxRatePerMinute = 30
	maxBurst         = 20

	// defaultHold is the hold after a refusal without Retry-After.
	defaultHold = time.Hour
)

// Sessions resolves LinkedIn Accounts to go-linkedin Sessions. It throttles
// their traffic and stops it for an Account whose session LinkedIn refused.
type Sessions struct {
	client   *golinkedin.Client
	opts     []golinkedin.Option
	state    *store.PlatformState[lstore.State]
	status   *session.Status
	throttle *throttle.Throttle
	deadline time.Duration
	logger   *slog.Logger
	secret   func(...string)
}

// NewSessions builds the go-linkedin client on the platform_state row of db.
// Every cookie and device id that it loads or saves goes to secret, so that a
// redactor can remove them from logs. A nil clock selects the system clock.
// opts go to golinkedin.New after the store.
func NewSessions(db *store.DB, limits config.Limits, logger *slog.Logger, secret func(...string), clock throttle.Clock, opts ...golinkedin.Option) (*Sessions, error) {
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
		state:    store.NewPlatformState[lstore.State](db, platform),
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

// connect builds the go-linkedin client on the stored state.
func (s *Sessions) connect() error {
	client, err := golinkedin.New(append([]golinkedin.Option{
		golinkedin.WithStore(secretStore{Store: s.state, secret: s.secret}),
	}, s.opts...)...)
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
	return s.connect()
}

// session returns the Session of account and sends nothing to LinkedIn. A dead
// or unknown Account fails with needs_import.
func (s *Sessions) session(ctx context.Context, account string) (*golinkedin.Session, error) {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return nil, err
	}
	if !since.IsZero() {
		return nil, tools.NeedsImport(fmt.Sprintf("linkedin account %q needs a new cookie import", account), nil)
	}
	sess, err := s.client.Use(ctx, account)
	if err != nil {
		return nil, tools.NeedsImport(fmt.Sprintf("linkedin account %q is not imported", account), err)
	}
	return sess, nil
}

// refused marks account after LinkedIn refused its session with err, and
// returns the error of the call. gen is the import generation that the call
// began at.
func (s *Sessions) refused(ctx context.Context, account string, gen uint64, err error) error {
	reason := deadReason(err)
	if s.status.Reject(ctx, account, gen, reason, slog.Int("status", httpStatus(err))) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "linkedin session replaced during the call; retry", Err: err}
	}
	if reason == reasonChallenge {
		return tools.NeedsImport(fmt.Sprintf("linkedin asks for a verification of account %q: the Owner completes it in a browser and imports the cookie again", account), err)
	}
	return tools.NeedsImport(fmt.Sprintf("linkedin account %q needs a new cookie import", account), err)
}

const (
	reasonExpired   = "session_expired"
	reasonChallenge = "challenge"
)

// deadReason names why LinkedIn refused the session, or returns "". It reads
// the HTTP answer only: a gql.GraphQLError wraps the same sentinels for a
// service behind the endpoint, which says nothing about the session.
func deadReason(err error) string {
	apiErr, ok := errors.AsType[*transport.APIError](err)
	switch {
	case !ok:
		return ""
	case errors.Is(apiErr, transport.ErrSessionExpired):
		return reasonExpired
	case errors.Is(apiErr, transport.ErrChallenge):
		return reasonChallenge
	}
	return ""
}

// isRateLimited is the throttle hook: LinkedIn answered HTTP 429 or 999.
func isRateLimited(err error) bool {
	apiErr, ok := errors.AsType[*transport.APIError](err)
	return ok && errors.Is(apiErr, transport.ErrRateLimited)
}

// holdEnd is the throttle hook that ends the hold after a refusal.
func holdEnd(now time.Time, err error) time.Time {
	var retryAfter time.Duration
	if apiErr, ok := errors.AsType[*transport.APIError](err); ok {
		retryAfter = apiErr.RetryAfter
	}
	return now.Add(cmp.Or(retryAfter, defaultHold))
}

// httpStatus returns the HTTP status of a refusal, or 0.
func httpStatus(err error) int {
	if apiErr, ok := errors.AsType[*transport.APIError](err); ok {
		return apiErr.Status
	}
	return 0
}

// secretStore passes every secret of a State to secret before it reaches the
// database or go-linkedin.
type secretStore struct {
	lstore.Store
	secret func(...string)
}

func (s secretStore) Load(ctx context.Context) (*lstore.State, error) {
	st, err := s.Store.Load(ctx)
	if st != nil {
		s.register(st)
	}
	return st, err
}

func (s secretStore) Save(ctx context.Context, st *lstore.State) error {
	s.register(st)
	return s.Store.Save(ctx, st)
}

func (s secretStore) register(st *lstore.State) {
	values := []string{st.Identity.UDID}
	for _, a := range st.Accounts {
		values = append(values, a.Liat, a.CSRF)
	}
	s.secret(values...)
}

// cookieValue returns the value of an li_at cookie, given with or without its
// name and attributes.
func cookieValue(cookie string) string {
	v, _, _ := strings.Cut(cookie, ";")
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "li_at="))
}

// Package instagram is the Instagram adapter: it imports and lists Instagram
// Accounts, and serves the Instagram tools through go-instagram.
package instagram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"sync"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/api"
	istore "github.com/CappyT/go-instagram/store"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform = "instagram"

	// maxRatePerMinute and maxBurst cap the config limits, which come from the
	// budget of Reddit. Instagram publishes no limit.
	maxRatePerMinute = 30
	maxBurst         = 10

	// holdTime is the hold after a refusal: go-instagram gives no Retry-After.
	holdTime = time.Hour

	// minSecretLen keeps short values such as the claim "0" or a region code out
	// of the redactor, which would remove them from every log line.
	minSecretLen = 8
)

// Sessions resolves Instagram Accounts to go-instagram Sessions. It throttles
// their traffic and stops it for an Account whose session Instagram refused.
type Sessions struct {
	client   *goinstagram.Client
	opts     []goinstagram.Option
	state    *store.PlatformState[istore.State]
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

// cachedSession is the one Session of an Account, with the values of its last
// save. go-instagram keeps a rotated cookie in the Session only.
type cachedSession struct {
	*goinstagram.Session
	cookies map[string]string
	claim   string
}

func newCachedSession(sess *goinstagram.Session) *cachedSession {
	return &cachedSession{Session: sess, cookies: sess.Cookies(), claim: sess.WwwClaim()}
}

// NewSessions builds the go-instagram client on the platform_state row of db.
// Every cookie and device id that it loads or saves goes to secret, so that a
// redactor can remove them from logs. A nil clock selects the system clock.
// opts go to goinstagram.New after the store.
func NewSessions(db *store.DB, limits config.Limits, logger *slog.Logger, secret func(...string), clock throttle.Clock, opts ...goinstagram.Option) (*Sessions, error) {
	th, err := throttle.New(throttle.Config{
		RatePerMinute: min(limits.RatePerMinute, maxRatePerMinute),
		Burst:         min(limits.Burst, maxBurst),
		MaxWait:       limits.MaxWait,
		IsRateLimited: isRateLimited,
		WindowEnd:     func(now time.Time, _ error) time.Time { return now.Add(holdTime) },
		Holds:         db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	s := &Sessions{
		opts:     opts,
		state:    store.NewPlatformState[istore.State](db, platform),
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

// connect builds the go-instagram client on the stored state and drops the
// Sessions of the previous one.
func (s *Sessions) connect() error {
	client, err := s.newClient(&secretStore{Store: s.state, secret: s.addSecrets})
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

func (s *Sessions) newClient(st istore.Store) (*goinstagram.Client, error) {
	return goinstagram.New(append([]goinstagram.Option{goinstagram.WithStore(st)}, s.opts...)...)
}

// session returns the Session of account and sends nothing to Instagram. A
// dead or unknown Account fails with needs_import.
func (s *Sessions) session(ctx context.Context, account string) (*goinstagram.Session, error) {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return nil, err
	}
	if !since.IsZero() {
		return nil, tools.NeedsImport(fmt.Sprintf("instagram account %q needs a new cookie import", account), nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cache[account]; c != nil {
		return c.Session, nil
	}
	sess, err := s.client.Use(ctx, account)
	if err != nil {
		return nil, tools.NeedsImport(fmt.Sprintf("instagram account %q is not imported", account), err)
	}
	s.cache[account] = newCachedSession(sess)
	return sess, nil
}

// saveRotation stores the cookies and the claim that Instagram rotated during
// a call with sess. It saves nothing when an import replaced sess.
func (s *Sessions) saveRotation(ctx context.Context, account string, sess *goinstagram.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.cache[account]
	if last == nil || last.Session != sess {
		return
	}
	now := newCachedSession(sess)
	if maps.Equal(now.cookies, last.cookies) && now.claim == last.claim {
		return
	}
	// The rotation is lost if the deadline of the call stops the save.
	if err := sess.Save(context.WithoutCancel(ctx)); err != nil {
		s.logger.LogAttrs(ctx, slog.LevelError, "instagram session not saved",
			slog.String("account", account), slog.String("error", err.Error()))
		return
	}
	s.cache[account] = now
}

// refused marks account after Instagram refused its session with err, and
// returns the error of the call. gen is the import generation that the call
// began at.
func (s *Sessions) refused(ctx context.Context, account string, gen uint64, err error) error {
	reason := deadReason(err)
	if s.status.Reject(ctx, account, gen, reason, slog.Int("status", httpStatus(err))) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "instagram session replaced during the call; retry", Err: err}
	}
	if reason == reasonChallenge {
		return tools.NeedsImport(fmt.Sprintf("instagram asks for a verification of account %q: the Owner completes it in the app or in a browser and imports the cookies again", account), err)
	}
	return tools.NeedsImport(fmt.Sprintf("instagram account %q needs a new cookie import", account), err)
}

const (
	reasonExpired   = "session_expired"
	reasonChallenge = "challenge"
)

// deadReason names why Instagram refused the session, or returns "".
func deadReason(err error) string {
	switch {
	case errors.Is(err, api.ErrChallenge):
		return reasonChallenge
	case errors.Is(err, api.ErrLoginRequired):
		return reasonExpired
	}
	return ""
}

// isRateLimited is the throttle hook: Instagram asks for a pause, or blocks the
// actions of the Account. A refused session gets its dead mark instead.
func isRateLimited(err error) bool {
	if deadReason(err) != "" {
		return false
	}
	apiErr, ok := errors.AsType[*api.Error](err)
	return ok && (errors.Is(apiErr, api.ErrRateLimited) || apiErr.Envelope.Spam || apiErr.Envelope.Message == "feedback_required")
}

// httpStatus returns the HTTP status of a refusal, or 0.
func httpStatus(err error) int {
	if apiErr, ok := errors.AsType[*api.Error](err); ok {
		return apiErr.StatusCode
	}
	return 0
}

// withoutURL drops the request URL from err: its query holds the csrftoken and
// the device ids.
func withoutURL(err error) error {
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		return urlErr.Err
	}
	return err
}

// addSecrets passes values to the redactor.
func (s *Sessions) addSecrets(values ...string) {
	s.secret(slices.DeleteFunc(values, func(v string) bool { return len(v) < minSecretLen })...)
}

// cookieSecrets returns the values of cookies that no log may hold.
// ds_user_id is the public user id.
func cookieSecrets(cookies map[string]string) []string {
	var out []string
	for name, value := range cookies {
		if name != "ds_user_id" {
			out = append(out, value)
		}
	}
	return out
}

// secretStore passes every secret of a State to secret before it reaches the
// database or go-instagram. go-instagram keeps an Account in memory when its
// save fails, so the store puts the saved Accounts back.
type secretStore struct {
	istore.Store
	secret func(...string)
	saved  map[string]*istore.Account
}

func (s *secretStore) Load(ctx context.Context) (*istore.State, error) {
	st, err := s.Store.Load(ctx)
	if st != nil {
		s.register(st)
		s.saved = maps.Clone(st.Accounts)
	}
	return st, err
}

func (s *secretStore) Save(ctx context.Context, st *istore.State) error {
	s.register(st)
	if err := s.Store.Save(ctx, st); err != nil {
		st.Accounts = make(map[string]*istore.Account)
		maps.Copy(st.Accounts, s.saved)
		return err
	}
	s.saved = maps.Clone(st.Accounts)
	return nil
}

func (s *secretStore) register(st *istore.State) {
	id := st.Identity
	values := []string{
		id.DeviceID, id.FamilyDeviceID, id.PhoneID, id.GUID,
		id.AndroidID, id.MachineID, id.WaterfallID, id.AdvertisingID,
	}
	for _, a := range st.Accounts {
		values = append(append(values, a.WwwClaim), cookieSecrets(a.Cookies)...)
	}
	s.secret(values...)
}

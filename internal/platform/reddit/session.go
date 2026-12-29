// Package reddit is the Reddit adapter: it resolves Accounts to go-reddit
// Sessions and imports and lists Reddit Accounts.
package reddit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/CappyT/go-reddit"
	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
	rstore "github.com/CappyT/go-reddit/store"
	"github.com/CappyT/go-reddit/transport"

	"github.com/CappyT/reach-mcp/internal/session"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const platform = "reddit"

// The error codes that this package uses.
const (
	CodeNeedsImport = tools.CodeNeedsImport
	CodeRateLimited = tools.CodeRateLimited
	CodeUpstream    = tools.CodeUpstream
	CodeInternal    = tools.CodeInternal
)

// CodeError is a failed call whose message starts with a stable code.
type CodeError = tools.Error

// Sessions resolves Reddit Accounts to go-reddit Sessions and stops traffic
// for Accounts whose session Reddit rejected.
type Sessions struct {
	client *reddit.Client
	opts   []reddit.Option
	db     *store.DB
	state  *store.PlatformState[rstore.State]
	status *session.Status
	logger *slog.Logger
	secret func(...string)
}

// NewSessions builds the go-reddit client on the platform_state row of db.
// Every cookie, token and device secret it loads or saves goes to secret, so
// that a redactor can remove them from logs. opts go to reddit.New after the
// store and the logger.
func NewSessions(db *store.DB, logger *slog.Logger, secret func(...string), opts ...reddit.Option) (*Sessions, error) {
	s := &Sessions{
		opts:   opts,
		db:     db,
		state:  store.NewPlatformState[rstore.State](db, platform),
		status: session.New(db, platform, logger),
		logger: logger,
		secret: secret,
	}
	if err := s.connect(); err != nil {
		return nil, err
	}
	return s, nil
}

// connect builds the go-reddit client on the stored state.
func (s *Sessions) connect() error {
	// Reddit sends machine translations in place of the original text unless the
	// app turns them off.
	profile := transport.DefaultProfile()
	profile.Translations = "disabled"
	client, err := reddit.New(append([]reddit.Option{
		reddit.WithStore(secretStore{Store: s.state, secret: s.secret}),
		reddit.WithLogger(s.logger),
		reddit.WithProfile(profile),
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

// mintContext returns the context of a step that can mint a token. go-reddit
// finishes a mint after its caller left, and saves the rotated cookie then. In
// a shared database the caller stays, so that the save happens under its lock.
func (s *Sessions) mintContext(ctx context.Context) context.Context {
	if s.db.Shared() {
		return context.WithoutCancel(ctx)
	}
	return ctx
}

// Session returns the Session of account. A dead or unknown Account fails
// with needs_import and sends nothing to Reddit.
func (s *Sessions) Session(ctx context.Context, account string) (*reddit.Session, error) {
	if err := s.Ready(ctx, account); err != nil {
		return nil, err
	}
	gen := s.Generation(account)
	sess, err := s.client.Use(s.mintContext(ctx), account)
	if err != nil {
		return nil, s.mintError(ctx, account, s.Check(ctx, account, gen, err))
	}
	return sess, nil
}

// Ready fails with needs_import when account is dead or not imported. It sends
// nothing to Reddit and takes no throttle budget.
func (s *Sessions) Ready(ctx context.Context, account string) error {
	since, err := s.status.DeadSince(ctx, account)
	if err != nil {
		return err
	}
	if !since.IsZero() {
		return needsImport(account, nil)
	}
	if !slices.Contains(s.client.Accounts(ctx), account) {
		return &CodeError{Code: CodeNeedsImport, Msg: fmt.Sprintf("reddit account %q is not imported", account)}
	}
	return nil
}

// Generation returns the import count of account. A caller takes it before a
// call and passes it to Check.
func (s *Sessions) Generation(account string) uint64 { return s.status.Generation(account) }

// Check classifies the error of a call made for account, which began at
// import generation gen. A rejected session marks the Account dead and becomes
// needs_import, unless a good import landed while the call ran; then the call
// fails as upstream and the Account stays usable. A failed state save becomes
// internal. Any other error comes back unchanged.
func (s *Sessions) Check(ctx context.Context, account string, gen uint64, err error) error {
	if err == nil {
		return nil
	}
	if _, coded := errors.AsType[*CodeError](err); coded {
		return err
	}
	reason := deadReason(err)
	apiErr, isAPI := errors.AsType[*auth.APIError](err)
	if reason != "" {
		status := 0
		if isAPI {
			status = apiErr.Status
		}
		if s.status.Reject(ctx, account, gen, reason, slog.Int("status", status)) {
			return &CodeError{Code: CodeUpstream, Msg: "reddit session replaced during the call; retry", Err: err}
		}
	}
	if isAPI {
		level := slog.LevelWarn
		if reason != "" {
			level = slog.LevelError
		}
		s.logger.LogAttrs(ctx, level, "reddit token mint failed",
			slog.String("account", account), slog.Int("status", apiErr.Status))
	}
	switch {
	case reason != "":
		return needsImport(account, err)
	case errors.Is(err, store.ErrNotSaved):
		s.logger.LogAttrs(ctx, slog.LevelError, "reddit session state not saved",
			slog.String("account", account), slog.String("error", err.Error()))
		return &CodeError{Code: CodeInternal, Msg: "session state not saved", Err: err}
	}
	return err
}

// mintError gives a failed Use a code without the response body.
func (s *Sessions) mintError(ctx context.Context, account string, err error) error {
	if _, ok := errors.AsType[*CodeError](err); ok {
		return err
	}
	if errors.Is(err, auth.ErrRateLimited) {
		return &CodeError{Code: CodeRateLimited, Msg: "reddit token mint rate limited", Err: err}
	}
	if apiErr, ok := errors.AsType[*auth.APIError](err); ok {
		return &CodeError{Code: CodeUpstream, Msg: fmt.Sprintf("reddit token mint failed with HTTP %d", apiErr.Status), Err: err}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return &CodeError{Code: CodeUpstream, Msg: "reddit token mint: " + ctxErr.Error(), Err: err}
	}
	s.logger.LogAttrs(ctx, slog.LevelWarn, "reddit token mint failed",
		slog.String("account", account), slog.String("error", err.Error()))
	return &CodeError{Code: CodeUpstream, Msg: "reddit token mint failed", Err: err}
}

// isServerError reports a 5xx answer from GraphQL.
func isServerError(err error) bool {
	httpErr, ok := errors.AsType[*gql.HTTPError](err)
	return ok && httpErr.Status >= 500
}

func needsImport(account string, err error) error {
	return &CodeError{Code: CodeNeedsImport, Msg: fmt.Sprintf("reddit account %q needs a new cookie import", account), Err: err}
}

// deadReason names the dead session predicate that err
// matches, or returns "" when the session is not dead.
func deadReason(err error) string {
	// A 429 or 5xx body can carry NOT_AUTHENTICATED text; neither is a
	// rejected session.
	if IsRateLimited(err) || isServerError(err) {
		return ""
	}
	if apiErr, ok := errors.AsType[*auth.APIError](err); ok && apiErr.Is(auth.ErrBadCredentials) {
		return "bad_credentials"
	}
	switch {
	case errors.Is(err, auth.ErrUnexpectedSubject):
		return "unexpected_subject"
	case errors.Is(err, auth.ErrNoSessionCookie):
		return "no_session_cookie"
	case errors.Is(err, gql.ErrNotAuthenticated):
		return "not_authenticated"
	}
	return ""
}

// secretStore passes every secret of a State to secret before it reaches
// the database or go-reddit.
type secretStore struct {
	rstore.Store
	secret func(...string)
}

func (s secretStore) Load(ctx context.Context) (*rstore.State, error) {
	st, err := s.Store.Load(ctx)
	if st != nil {
		s.register(st)
	}
	return st, err
}

func (s secretStore) Save(ctx context.Context, st *rstore.State) error {
	s.register(st)
	return s.Store.Save(ctx, st)
}

func (s secretStore) register(st *rstore.State) {
	values := []string{st.Identity.AndroidID, st.Identity.VendorID, st.Identity.SessionID}
	if st.AnonToken != nil {
		values = append(values, st.AnonToken.AccessToken)
	}
	for _, a := range st.Accounts {
		values = append(values, cookieValue(a.SessionCookie))
		if a.Token != nil {
			values = append(values, a.Token.AccessToken)
		}
	}
	s.secret(values...)
}

// cookieValue strips the cookie name, so the secret matches the value with
// or without its "reddit_session=" prefix.
func cookieValue(cookie string) string {
	v := strings.TrimSpace(cookie)
	v, _, _ = strings.Cut(v, ";")
	v = strings.TrimPrefix(v, auth.SessionCookieName+"=")
	return strings.TrimSpace(v)
}

// Package amazon serves the Amazon catalog tools: anonymous storefront reads
// through go-amazon.
package amazon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	goamazon "github.com/CappyT/go-amazon"
	"github.com/CappyT/go-amazon/api"
	"github.com/CappyT/go-amazon/store"
	"github.com/CappyT/go-amazon/transport"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	platform    = "amazon"
	toolsetRead = "read"

	// holdAfterBlock is the hold after a 429 or 503 that survived the retries
	// of go-amazon.
	holdAfterBlock = 60 * time.Second
)

// Adapter serves the Amazon tools. Every call of an Account runs through its
// slot and its throttle, and every tool call under the call deadline.
type Adapter struct {
	accounts map[string]*account
	names    []string
	throttle *throttle.Throttle
	limits   config.Limits
	logger   *slog.Logger
}

// account is the state of one configured storefront.
type account struct {
	name        string
	marketplace transport.Marketplace
	client      *goamazon.Client
	// slot holds one token while a call of the Account runs.
	slot chan struct{}

	mu      sync.Mutex
	session *goamazon.Session
}

// memStore keeps no state: an anonymous Session has nothing to persist, and
// the server keeps its state in SQLite only.
type memStore struct{}

func (memStore) Load(context.Context) (*store.State, error) { return &store.State{Version: 1}, nil }
func (memStore) Save(context.Context, *store.State) error   { return nil }

// NewAdapter builds the adapter for the Accounts of cfg. A nil hc selects the
// TLS transport of go-amazon, a nil logger slog.Default() and a nil clock the
// system clock.
func NewAdapter(cfg config.Amazon, limits config.Limits, hc *http.Client, logger *slog.Logger, clock throttle.Clock) (*Adapter, error) {
	th, err := throttle.New(throttle.Config{
		RatePerMinute: limits.RatePerMinute,
		Burst:         limits.Burst,
		MaxWait:       limits.MaxWait,
		IsRateLimited: isBlocked,
		WindowEnd:     windowEnd,
	}, clock)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	a := &Adapter{
		accounts: make(map[string]*account, len(cfg.Accounts)),
		throttle: th,
		limits:   limits,
		logger:   logger,
	}
	for _, ac := range cfg.Accounts {
		m, ok := transport.Lookup(ac.Marketplace)
		if !ok {
			return nil, fmt.Errorf("amazon account %q: unknown marketplace %q", ac.Name, ac.Marketplace)
		}
		opts := []goamazon.Option{goamazon.WithMarketplace(m), goamazon.WithStore(memStore{})}
		if hc != nil {
			opts = append(opts, goamazon.WithHTTPClient(hc))
		}
		client, err := goamazon.New(opts...)
		if err != nil {
			return nil, fmt.Errorf("amazon account %q: %w", ac.Name, err)
		}
		a.accounts[ac.Name] = &account{name: ac.Name, marketplace: m, client: client, slot: make(chan struct{}, 1)}
		a.names = append(a.names, ac.Name)
	}
	return a, nil
}

// isBlocked is the throttle hook: Amazon answered 429 or 503, and the retries
// of go-amazon did not clear it.
func isBlocked(err error) bool {
	se, ok := errors.AsType[*api.StatusError](err)
	return ok && (se.StatusCode == http.StatusTooManyRequests || se.StatusCode == http.StatusServiceUnavailable)
}

func windowEnd(now time.Time, _ error) time.Time { return now.Add(holdAfterBlock) }

// Common holds the argument every Amazon tool takes.
type Common struct {
	Account string `json:"account,omitempty" jsonschema:"Amazon Account to act as, such as it; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// addTool returns the tool of spec, which runs h as the Account that the
// Client's grant resolves from the account argument.
func addTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddTool(spec, a.limits.CallDeadline, a.mapError, func(ctx context.Context, sc server.Call, in In) (Out, error) {
		return h(ctx, &call{a: a, acct: a.accounts[sc.Account], client: sc.Client, op: spec.Name}, in)
	})
}

// Tools returns every Amazon tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.searchTool(),
		a.productTool(),
	}
}

// call is one tool call as one Account.
type call struct {
	a      *Adapter
	acct   *account
	client string
	op     string
}

// do runs fn on the anonymous Session of the Account. The order is: the
// Account's one slot, the throttle token, the Session (created on first use),
// fn. A 429 or 503 that survives the retries of go-amazon holds the Account
// and drops the Session, so the first call after the hold starts a new one.
func (c *call) do(ctx context.Context, fn func(ctx context.Context, s *goamazon.Session) error) (err error) {
	defer func() {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		c.logCall(ctx, err)
	}()
	acct := c.acct
	select {
	case acct.slot <- struct{}{}:
		defer func() { <-acct.slot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	return c.a.throttle.Do(ctx, acct.name, func(ctx context.Context) error {
		s, err := acct.currentSession(ctx)
		if err != nil {
			return err
		}
		err = fn(ctx, s)
		if isBlocked(err) {
			acct.dropSession()
		}
		return err
	})
}

// currentSession returns the Session of the Account, or a new anonymous one.
// The slot makes the callers one at a time.
func (ac *account) currentSession(ctx context.Context) (*goamazon.Session, error) {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	if ac.session == nil {
		s, err := ac.client.Anonymous(ctx)
		if err != nil {
			return nil, err
		}
		ac.session = s
	}
	return ac.session, nil
}

func (ac *account) dropSession() {
	ac.mu.Lock()
	ac.session = nil
	ac.mu.Unlock()
}

// logCall writes the debug line of one call, for the tuning week to count
// requests per window. It holds no query and no product data. status is the
// HTTP code of a status error, 200 on success and 0 for any other error.
func (c *call) logCall(ctx context.Context, err error) {
	if !c.a.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	status := 0
	if err == nil {
		status = http.StatusOK
	} else if se, ok := errors.AsType[*api.StatusError](err); ok {
		status = se.StatusCode
	}
	_, held := errors.AsType[*throttle.RateLimitedError](err)
	c.a.logger.LogAttrs(ctx, slog.LevelDebug, "amazon call",
		slog.String("account", c.acct.name),
		slog.String("op", c.op),
		slog.Bool("ok", err == nil),
		slog.Int("status", status),
		slog.Bool("rate_limited", held || isBlocked(err)))
}

// mapError holds the Amazon branches of the error table in design.md. It
// returns nil for an error it does not know. A 429 or 503 never reaches it:
// the throttle turns it into a hold first.
func (a *Adapter) mapError(_ context.Context, _ string, err error) error {
	if se, ok := errors.AsType[*api.StatusError](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: fmt.Sprintf("amazon answered HTTP %d", se.StatusCode), Err: err}
	}
	return nil
}

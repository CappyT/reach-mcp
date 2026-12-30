// Package mail serves the mail tools: JMAP calls to a Stalwart mailbox
// through go-jmap.
package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
)

const (
	platform         = "mail"
	toolsetRead      = "read"
	toolsetAddresses = "addresses"

	// holdWithoutRetryAfter is the hold after a 429 that has no Retry-After.
	holdWithoutRetryAfter = 60 * time.Second
)

// Adapter serves the mail tools. Every JMAP request of a tool call runs
// through the Account's throttle, and every tool call under the call deadline.
type Adapter struct {
	accounts map[string]*account
	names    []string
	throttle *throttle.Throttle
	limits   config.Limits
	logger   *slog.Logger
	now      func() time.Time
}

// account is the state of one configured mail Account.
type account struct {
	name        string
	address     string
	maskedQuota int
	client      *jmap.Client
	slots       slots
	trash       trashCache
	// rejected holds the time Stalwart rejected the API key, or nil.
	rejected atomic.Pointer[time.Time]
}

// trashCache remembers the id of the trash mailbox between searches. The empty
// string stands for an unknown id and for an Account without a trash mailbox.
type trashCache struct {
	mu     sync.Mutex
	cached string
}

func (t *trashCache) id() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cached
}

func (t *trashCache) set(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cached = id
}

// NewAdapter builds the adapter for the Accounts of cfg. keys maps an Account
// name to its API key. A nil hc selects go-jmap's default client, a nil logger
// slog.Default() and a nil clock the system clock.
func NewAdapter(cfg config.Mail, limits config.Limits, keys map[string]string, hc *http.Client, logger *slog.Logger, clock throttle.Clock) (*Adapter, error) {
	th, err := throttle.New(throttle.Config{
		RatePerMinute: limits.RatePerMinute,
		Burst:         limits.Burst,
		MaxWait:       limits.MaxWait,
		IsRateLimited: jmap.IsRateLimited,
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
		now:      time.Now,
	}
	if clock != nil {
		a.now = clock.Now
	}
	for _, ac := range cfg.Accounts {
		key := keys[ac.Name]
		if key == "" {
			return nil, fmt.Errorf("mail account %q: the API key in %s is unset or empty", ac.Name, ac.APIKeyEnv)
		}
		a.accounts[ac.Name] = &account{
			name:        ac.Name,
			address:     ac.Address,
			maskedQuota: ac.MaskedQuota,
			client:      jmap.New(cfg.SessionURL, key, hc),
		}
		a.names = append(a.names, ac.Name)
	}
	return a, nil
}

// windowEnd is the throttle hook: a 429 holds the Account for the Retry-After
// of Stalwart, else for a fixed time.
func windowEnd(now time.Time, err error) time.Time {
	if rl, ok := errors.AsType[*jmap.RateLimitError](err); ok && rl.RetryAfter > 0 {
		return now.Add(rl.RetryAfter)
	}
	return now.Add(holdWithoutRetryAfter)
}

// Common holds the argument every mail tool takes.
type Common struct {
	Account string `json:"account,omitempty" jsonschema:"mail Account to act as; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// addTool returns the Read tool of spec, which runs h as the Account that the
// Client's grant resolves from the account argument.
func addTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddTool(spec, a.limits.CallDeadline, a.mapError, handler(a, spec.Name, h))
}

// addWriteTool is addTool for a Write tool. A mail Account is a dedicated Agent
// Account, so its writes need no Approval.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddUnattendedWriteTool(spec, a.limits.CallDeadline, a.mapError, handler(a, spec.Name, h))
}

func handler[In server.AccountArg, Out any](a *Adapter, op string, h func(ctx context.Context, c *call, in In) (Out, error)) func(context.Context, server.Call, In) (Out, error) {
	return func(ctx context.Context, sc server.Call, in In) (Out, error) {
		return h(ctx, &call{a: a, acct: a.accounts[sc.Account], client: sc.Client, op: op}, in)
	}
}

// Tools returns every mail tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.searchTool(),
		a.messagesTool(),
		a.listAddressesTool(),
		a.createAddressTool(),
		a.disableAddressTool(),
	}
}

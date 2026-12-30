package reddit

import (
	"context"
	"errors"
	"log/slog"

	reddit "github.com/CappyT/go-reddit"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const toolsetRead = "read"

// Adapter serves the Reddit tools. Every go-reddit operation of a tool call
// runs through the Account's throttle, and every tool call under the call
// deadline.
type Adapter struct {
	sessions *Sessions
	throttle *throttle.Throttle
	limits   config.Limits
	logger   *slog.Logger
}

// NewAdapter builds the adapter on sessions with the config limits. A nil
// clock selects the system clock.
func NewAdapter(sessions *Sessions, limits config.Limits, logger *slog.Logger, clock throttle.Clock) (*Adapter, error) {
	th, err := throttle.New(throttle.Config{
		RatePerMinute: limits.RatePerMinute,
		Burst:         limits.Burst,
		MaxWait:       limits.MaxWait,
		IsRateLimited: IsRateLimited,
		WindowEnd:     WindowEnd,
		Holds:         sessions.db.Holds(platform),
	}, clock)
	if err != nil {
		return nil, err
	}
	return &Adapter{sessions: sessions, throttle: th, limits: limits, logger: logger}, nil
}

// Common holds the arguments every Reddit tool takes.
type Common struct {
	Account     string `json:"account,omitempty" jsonschema:"Reddit Account to act as; defaults to the Client's default Account"`
	IncludeNSFW bool   `json:"include_nsfw,omitempty" jsonschema:"include items marked NSFW; default false"`
}

func (c Common) common() Common { return c }

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// input is the constraint of every tool's argument struct, which embeds Common.
type input interface {
	server.AccountArg
	common() Common
}

// call is one tool call as one Account. Its operations run one after the
// other: do is not safe for concurrent use.
type call struct {
	a       *Adapter
	account string
	nsfw    bool
	gen     uint64
	sess    *reddit.Session
}

// do runs one go-reddit operation: one throttle token, then fn on the
// Session's GraphQL client. A dead or unknown Account fails first, without a
// token. The first operation of a call resolves the Session inside its token,
// so a mint 429 holds the Account. On NOT_AUTHENTICATED, do mints once from
// the cookie and retries fn once. A good mint proves the cookie alive, so a
// second NOT_AUTHENTICATED fails as upstream and never marks the Account.
func (c *call) do(ctx context.Context, op string, fn func(ctx context.Context, gc *gql.Client) error) error {
	if err := c.a.sessions.Ready(ctx, c.account); err != nil {
		return err
	}
	err := c.a.throttle.Do(ctx, c.account, func(ctx context.Context) error {
		if c.sess == nil {
			c.gen = c.a.sessions.Generation(c.account)
			sess, err := c.a.sessions.Session(ctx, c.account)
			if err != nil {
				return err
			}
			c.sess = sess
		}
		stale, err := c.sess.Token(c.a.sessions.mintContext(ctx))
		if err != nil {
			return c.a.sessions.mintError(ctx, c.account, c.a.sessions.Check(ctx, c.account, c.gen, err))
		}
		err = fn(ctx, c.sess.GQL())
		c.a.logCall(ctx, c, op, err)
		if !errors.Is(err, gql.ErrNotAuthenticated) || IsRateLimited(err) || isServerError(err) {
			return err
		}
		if rerr := c.sess.Refresh(c.a.sessions.mintContext(ctx), stale); rerr != nil {
			return c.a.sessions.mintError(ctx, c.account, c.a.sessions.Check(ctx, c.account, c.gen, rerr))
		}
		err = fn(ctx, c.sess.GQL())
		c.a.logCall(ctx, c, op, err)
		if errors.Is(err, gql.ErrNotAuthenticated) && !IsRateLimited(err) {
			return &tools.Error{Code: tools.CodeUpstream, Msg: "reddit refused " + op + " as not authenticated with a fresh token", Err: err}
		}
		return err
	})
	return c.a.sessions.Check(ctx, c.account, c.gen, err)
}

// logCall writes one debug line per request that an operation sent, for the
// count requests per window. Logged-in gql-fed answers carry
// no x-ratelimit-* headers (measured 2026-11-11), so the budget fields appear
// only when a response had them.
func (a *Adapter) logCall(ctx context.Context, c *call, op string, err error) {
	if !a.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	attrs := []slog.Attr{
		slog.String("account", c.account),
		slog.String("op", op),
		slog.Bool("ok", err == nil),
		slog.Bool("rate_limited", IsRateLimited(err)),
	}
	if rl, ok := c.sess.LastRateLimit(); ok {
		attrs = append(attrs,
			slog.Float64("used", rl.Used),
			slog.Float64("remaining", rl.Remaining),
			slog.Duration("reset", rl.Reset))
	}
	a.logger.LogAttrs(ctx, slog.LevelDebug, "reddit call", attrs...)
}

// addTool returns a Read tool of the Toolset read that runs h as the Account
// the Client's grant resolves from the account argument. shape, when not nil,
// edits the tool before it is added: enums, bounds, or a hand-written output
// schema for a type that jsonschema cannot infer.
func addTool[In input, Out any](a *Adapter, name, description string, shape func(*mcp.Tool), h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	return addToolIn(a, toolsetRead, name, description, shape, h)
}

// addToolIn is addTool for a Read tool of another Toolset.
func addToolIn[In input, Out any](a *Adapter, toolset, name, description string, shape func(*mcp.Tool), h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec := server.ToolSpec{
		Name: name, Description: description, Platform: platform, Toolset: toolset,
		Shape: shape, Logger: a.logger,
	}
	return server.AddTool(spec, a.limits.CallDeadline, a.mapError, func(ctx context.Context, c server.Call, in In) (Out, error) {
		return h(ctx, &call{a: a, account: c.Account, nsfw: in.common().IncludeNSFW}, in)
	})
}

// schemaFor returns the inferred JSON schema of T, for a shape function to
// edit.
func schemaFor[T any]() *jsonschema.Schema { return server.SchemaFor[T]() }

// Tools returns every Reddit tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.feedTool(),
		a.postsTool(),
		a.postStatsTool(),
		a.commentsTool(),
		a.commentStatsTool(),
		a.subredditTool(),
		a.requirementsTool(),
		a.wikiTool(),
		a.userTool(),
		a.userCommentsTool(),
		a.searchTool(),
		a.inboxTool(),
		a.subscriptionsTool(),
		a.conversationsTool(),
		a.messagesTool(),
		a.sendMessageTool(),
		a.createPostTool(),
		a.createCommentTool(),
		a.editTool(),
		a.deleteTool(),
		a.updateProfileTool(),
	}
}

package youtube

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	goyoutube "github.com/CappyT/go-youtube"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const toolsetRead = "read"

// Adapter serves the YouTube tools. Every go-youtube call of a tool runs through
// the throttle of its Account, and every tool call under the call deadline.
type Adapter struct {
	sessions *Sessions
	limits   config.Limits
	logger   *slog.Logger
	// now gives the day that the analytics end at.
	now func() time.Time
}

// NewAdapter builds the adapter on sessions with the config limits.
func NewAdapter(sessions *Sessions, limits config.Limits, logger *slog.Logger) *Adapter {
	return &Adapter{sessions: sessions, limits: limits, logger: logger, now: time.Now}
}

// Common holds the argument every tool of an Account of the Owner takes.
type Common struct {
	Account string `json:"account,omitempty" jsonschema:"YouTube Account to act as; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// Public stands in for Common in a public tool, which takes no account.
type Public struct{}

// AccountName implements server.AccountArg.
func (Public) AccountName() string { return "" }

// call is one tool call as one Account.
type call struct {
	a       *Adapter
	account string
	// approved, when not nil, holds the only channel that the call may act as.
	approved *pin
}

// do runs fn, one go-youtube call, on the Session of an Account of the Owner:
// one throttle token, then fn. op is the name of the go-youtube function. A dead
// or unknown Account fails first, without a token.
func (c *call) do(ctx context.Context, op string, fn func(ctx context.Context, sess *goyoutube.Session) error) error {
	s := c.a.sessions
	if _, err := s.session(ctx, c.account); err != nil {
		return err
	}
	return s.throttle.Do(ctx, c.account, func(ctx context.Context) error {
		gen := s.status.Generation(c.account)
		// Another call can mark the Account while this one waits for its token.
		sess, err := s.session(ctx, c.account)
		if err != nil {
			return err
		}
		if c.approved != nil && sess.ChannelID() != c.approved.Channel {
			return &tools.Error{Code: tools.CodeNotApproved, Msg: fmt.Sprintf("account %q now acts as another channel than the one that the Owner approved: nothing was sent. Repeat the call to ask again", c.account)}
		}
		err = fn(ctx, sess)
		s.saveRotation(ctx, c.account, sess)
		c.logCall(ctx, c.account, op, err, isRateLimited(err))
		if deadReason(err) != "" {
			return s.refused(ctx, c.account, gen, err)
		}
		return err
	})
}

// own is do for a go-youtube function with a result.
func own[T any](ctx context.Context, c *call, op string, fn func(ctx context.Context, sess *goyoutube.Session) (T, error)) (out T, err error) {
	err = c.do(ctx, op, func(ctx context.Context, sess *goyoutube.Session) (err error) {
		out, err = fn(ctx, sess)
		return err
	})
	return out, err
}

// public runs fn, one go-youtube call, as the anonymous Account, whatever the
// Account of c is.
func public[T any](ctx context.Context, c *call, op string, fn func(ctx context.Context, sess *goyoutube.Session) (T, error)) (out T, err error) {
	s := c.a.sessions
	err = s.anonymous.Do(ctx, config.AnonymousAccount, func(ctx context.Context) (err error) {
		out, err = fn(ctx, s.client.Anonymous())
		c.logCall(ctx, config.AnonymousAccount, op, err, isBlocked(err))
		return err
	})
	return out, err
}

// logCall writes the debug line of one go-youtube call.
func (c *call) logCall(ctx context.Context, account, op string, err error, limited bool) {
	c.a.logger.LogAttrs(ctx, slog.LevelDebug, "youtube call",
		slog.String("account", account),
		slog.String("op", op),
		slog.Bool("ok", err == nil),
		slog.Int("status", httpStatus(err)),
		slog.Bool("rate_limited", limited))
}

// channel returns the Session of the Account, which names its channel. It sends
// nothing, and fails for an Account without a channel.
func (c *call) channel(ctx context.Context) (*goyoutube.Session, error) {
	sess, err := c.a.sessions.session(ctx, c.account)
	if err != nil {
		return nil, err
	}
	if sess.ChannelID() == "" {
		return nil, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("account %q has no youtube channel", c.account)}
	}
	return sess, nil
}

// addTool returns a Read tool that runs h as the Account the Client's grant
// resolves from the account argument. enums lists the values of the arguments
// that take a fixed set.
func addTool[In server.AccountArg, Out any](a *Adapter, name, description string, enums map[string][]any, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	return addReadTool(a, server.ToolSpec{Name: name, Description: description}, enums, h)
}

// addPublicTool is addTool for a tool that runs as the anonymous Account.
func addPublicTool[In server.AccountArg, Out any](a *Adapter, name, description string, enums map[string][]any, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	return addReadTool(a, server.ToolSpec{Name: name, Description: description, Public: true}, enums, h)
}

func addReadTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, enums map[string][]any, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Toolset, spec.Logger = platform, toolsetRead, a.logger
	spec.Shape = func(tool *mcp.Tool) {
		s := server.SchemaFor[In]()
		for arg, values := range enums {
			s.Properties[arg].Enum = values
		}
		tool.InputSchema = s
	}
	return server.AddTool(spec, a.limits.CallDeadline, a.mapError, func(ctx context.Context, c server.Call, in In) (Out, error) {
		return h(ctx, &call{a: a, account: c.Account}, in)
	})
}

// pageToken is the page token of every paged tool. It binds the page to the
// tool and the query that made it.
type pageToken struct {
	Tool  string   `json:"t"`
	Query []string `json:"q,omitempty"`
	// Next is the page argument of go-youtube.
	Next string `json:"n,omitempty"`
	// Replies is true for a page of replies in the comments tool.
	Replies bool `json:"r,omitzero"`
	// Line is the next line of a transcript.
	Line int `json:"l,omitzero"`
}

// readPageToken returns the token of an earlier call of tool with query, or a
// token of the first page when text is empty.
func readPageToken(text, tool string, query ...string) (pageToken, error) {
	first := pageToken{Tool: tool, Query: query}
	if text == "" {
		return first, nil
	}
	var tok pageToken
	if err := tools.DecodePageToken(text, &tok); err != nil {
		return pageToken{}, err
	}
	if tok.Tool != tool || !slices.Equal(tok.Query, query) {
		return pageToken{}, tools.Invalid("page_token belongs to another tool or to other arguments")
	}
	return tok, nil
}

// next returns the token of the page that go-youtube calls page, or "" after the
// last page.
func (p pageToken) next(page string) string {
	if page == "" {
		return ""
	}
	p.Next = page
	return tools.EncodePageToken(p)
}

// Tools returns every YouTube tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.searchTool(),
		a.videoTool(),
		a.transcriptTool(),
		a.commentsTool(),
		a.channelTool(),
		a.channelVideosTool(),
		a.playlistTool(),
		a.feedTool(),
		a.subscriptionsTool(),
		a.playlistsTool(),
		a.notificationsTool(),
		a.channelStatsTool(),
		a.videoStatsTool(),
		a.createCommentTool(),
		a.editCommentTool(),
		a.deleteCommentTool(),
		a.createPostTool(),
	}
}

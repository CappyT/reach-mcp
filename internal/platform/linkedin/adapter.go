package linkedin

import (
	"context"
	"log/slog"
	"slices"

	golinkedin "github.com/CappyT/go-linkedin"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// pageSize is the page that every paged read asks for, the size that ran live.
const pageSize = 10

// Adapter serves the LinkedIn tools. Every go-linkedin call of a tool runs
// through the Account's throttle, and every tool call under the call deadline.
type Adapter struct {
	sessions *Sessions
	limits   config.Limits
	logger   *slog.Logger
}

// NewAdapter builds the adapter on sessions with the config limits.
func NewAdapter(sessions *Sessions, limits config.Limits, logger *slog.Logger) *Adapter {
	return &Adapter{sessions: sessions, limits: limits, logger: logger}
}

// Common holds the argument every LinkedIn tool takes.
type Common struct {
	Account string `json:"account,omitempty" jsonschema:"LinkedIn Account to act as; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// call is one tool call as one Account.
type call struct {
	a       *Adapter
	account string
}

// do runs fn, one go-linkedin call, on the GraphQL client of the Account's
// Session: one throttle token, then fn. op is the name of the go-linkedin
// function. A dead or unknown Account fails first, without a token.
func (c *call) do(ctx context.Context, op string, fn func(ctx context.Context, gc *gql.Client) error) error {
	return c.doSession(ctx, op, func(ctx context.Context, sess *golinkedin.Session) error { return fn(ctx, sess.GQL()) })
}

// doSession is do for a function that needs more of the Session.
func (c *call) doSession(ctx context.Context, op string, fn func(ctx context.Context, sess *golinkedin.Session) error) error {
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
		err = fn(ctx, sess)
		c.logCall(ctx, op, err)
		switch {
		case err == nil:
			return nil
		case deadReason(err) != "":
			return s.refused(ctx, c.account, gen, err)
		}
		return &callError{op: op, err: err}
	})
}

// logCall writes the debug line of one go-linkedin call.
func (c *call) logCall(ctx context.Context, op string, err error) {
	c.a.logger.LogAttrs(ctx, slog.LevelDebug, "linkedin call",
		slog.String("account", c.account),
		slog.String("op", op),
		slog.Bool("ok", err == nil),
		slog.Int("status", httpStatus(err)),
		slog.Bool("rate_limited", isRateLimited(err)))
}

// member returns the member that ref names, or the Account's own member for an
// empty ref. It sends nothing.
func (c *call) member(ctx context.Context, ref string) (string, error) {
	if ref == "" {
		sess, err := c.a.sessions.session(ctx, c.account)
		if err != nil {
			return "", err
		}
		return sess.MemberID, nil
	}
	id, err := profile.ParseRef(ref)
	if err != nil {
		return "", tools.Invalid(err.Error())
	}
	return id, nil
}

// addTool returns a Read tool of the Toolset read that runs h as the Account
// the Client's grant resolves from the account argument. enums lists the
// values of the arguments that take a fixed set.
func addTool[In server.AccountArg, Out any](a *Adapter, name, description string, enums map[string][]any, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	return addToolIn(a, "read", name, description, enums, h)
}

// addToolIn is addTool for a Read tool of another Toolset.
func addToolIn[In server.AccountArg, Out any](a *Adapter, toolset, name, description string, enums map[string][]any, h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec := server.ToolSpec{
		Name: name, Description: description, Platform: platform, Toolset: toolset, Logger: a.logger,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[In]()
			for arg, values := range enums {
				s.Properties[arg].Enum = values
			}
			tool.InputSchema = s
		},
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
	// Thread is the comment thread of linkedin_get_comments.
	Thread string `json:"d,omitempty"`
	Start  int    `json:"s"`
	Token  string `json:"p,omitempty"`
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

// options selects the page of the token.
func (p pageToken) options() model.PageOptions {
	return model.PageOptions{Count: pageSize, Start: p.Start, Token: p.Token}
}

// next returns the token of the page after p, or "" on the last page.
func (p pageToken) next(o *model.PageOptions) string {
	if o == nil {
		return ""
	}
	p.Start, p.Token = o.Start, o.Token
	return tools.EncodePageToken(p)
}

// at returns the token of the page at cursor, or "" when cursor is empty.
func (p pageToken) at(cursor string) string {
	if cursor == "" {
		return ""
	}
	p.Token = cursor
	return tools.EncodePageToken(p)
}

// Tools returns every LinkedIn tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.feedTool(),
		a.postTool(),
		a.commentsTool(),
		a.profileTool(),
		a.memberPostsTool(),
		a.searchTool(),
		a.notificationsTool(),
		a.postStatsTool(),
		a.contentStatsTool(),
		a.conversationsTool(),
		a.messagesTool(),
		a.sendMessageTool(),
		a.createPostTool(),
		a.editPostTool(),
		a.deletePostTool(),
		a.createCommentTool(),
		a.updateProfileTool(),
		a.profileFormTool(),
		a.saveProfileFormTool(),
	}
}

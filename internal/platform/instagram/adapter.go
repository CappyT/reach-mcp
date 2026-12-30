package instagram

import (
	"context"
	"log/slog"
	"slices"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

// Adapter serves the Instagram tools. Every go-instagram call of a tool runs
// through the Account's throttle, and every tool call under the call deadline.
type Adapter struct {
	sessions *Sessions
	limits   config.Limits
	logger   *slog.Logger
	// fetchImage downloads the pictures of a new post.
	fetchImage func(ctx context.Context, url string) (*webimage.Image, error)
}

// NewAdapter builds the adapter on sessions with the config limits.
func NewAdapter(sessions *Sessions, limits config.Limits, logger *slog.Logger) *Adapter {
	return &Adapter{sessions: sessions, limits: limits, logger: logger, fetchImage: webimage.Fetch}
}

// Common holds the argument every Instagram tool takes.
type Common struct {
	Account string `json:"account,omitempty" jsonschema:"Instagram Account to act as; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c Common) AccountName() string { return c.Account }

// call is one tool call as one Account.
type call struct {
	a       *Adapter
	account string
}

// do runs fn, one go-instagram call, on the Account's Session: one throttle
// token, then fn. op is the name of the go-instagram function. A dead or
// unknown Account fails first, without a token.
func (c *call) do(ctx context.Context, op string, fn func(ctx context.Context, sess *goinstagram.Session) error) error {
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
		err = withoutURL(fn(ctx, sess))
		s.saveRotation(ctx, c.account, sess)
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

// logCall writes the debug line of one go-instagram call.
func (c *call) logCall(ctx context.Context, op string, err error) {
	c.a.logger.LogAttrs(ctx, slog.LevelDebug, "instagram call",
		slog.String("account", c.account),
		slog.String("op", op),
		slog.Bool("ok", err == nil),
		slog.Int("status", httpStatus(err)),
		slog.Bool("rate_limited", isRateLimited(err)))
}

// ownID returns the user id of the Account. It sends nothing.
func (c *call) ownID(ctx context.Context) (string, error) {
	sess, err := c.a.sessions.session(ctx, c.account)
	if err != nil {
		return "", err
	}
	return sess.UserID(), nil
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
// tool and the query that made it. Each tool uses its own cursor fields.
type pageToken struct {
	Tool  string   `json:"t"`
	Query []string `json:"q,omitempty"`
	// UserID is the user of instagram_get_user_posts.
	UserID string `json:"u,omitempty"`
	MinID  string `json:"n,omitempty"`
	MaxID  string `json:"x,omitempty"`
	// RankToken and PageToken page the account search.
	RankToken string `json:"r,omitempty"`
	PageToken string `json:"p,omitempty"`
	// FirstRecord and Page page the notifications.
	FirstRecord string `json:"f,omitempty"`
	Page        int    `json:"i,omitzero"`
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

// next returns the token of the page at the cursor minID, else at maxID, or ""
// when both are empty.
func (p pageToken) next(minID, maxID string) string {
	if minID == "" && maxID == "" {
		return ""
	}
	p.MinID, p.MaxID = minID, maxID
	if minID != "" {
		p.MaxID = ""
	}
	return tools.EncodePageToken(p)
}

// Tools returns every Instagram tool of this build.
func (a *Adapter) Tools() []server.Tool {
	return []server.Tool{
		a.profileTool(),
		a.userPostsTool(),
		a.postTool(),
		a.commentsTool(),
		a.searchTool(),
		a.notificationsTool(),
		a.postStatsTool(),
		a.accountStatsTool(),
		a.audienceStatsTool(),
		a.conversationsTool(),
		a.messagesTool(),
		a.sendMessageTool(),
		a.createPostTool(),
		a.editPostTool(),
		a.deletePostTool(),
		a.createCommentTool(),
		a.updateProfileTool(),
	}
}

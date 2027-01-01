package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// elicitWait is how long a call waits for the Owner to answer in the Client.
const elicitWait = 10 * time.Minute

// approvedKey holds the pin of a call that the Owner approved.
type approvedKey struct{}

func approvedPin(ctx context.Context) (pin json.RawMessage, ok bool) {
	pin, ok = ctx.Value(approvedKey{}).(json.RawMessage)
	return pin, ok
}

// approveWrites asks the Owner before a call to a tool that needs an Approval
// goes on. A Client with elicitation shows the question itself. For any other
// Client the call becomes a Pending write, or fails when approvals is nil.
func approveWrites(all []Tool, g *access.Grant, guard Guard, approvals *Approvals) mcp.Middleware {
	gated := map[string]Tool{}
	for _, t := range all {
		if t.NeedsApproval && g.AllowsTool(t.Tool) {
			gated[t.Name] = t
		}
	}
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok {
				return next(ctx, method, req)
			}
			t, ok := gated[p.Name]
			if !ok {
				return next(ctx, method, req)
			}
			var pre preview
			describe := func(ctx context.Context) (err error) {
				pre, err = t.preview(ctx, g, p.Arguments)
				return err
			}
			var err error
			if guard != nil {
				err = guard(ctx, t.Platform, describe)
			} else {
				err = describe(ctx)
			}
			if err != nil {
				return failed(err), nil
			}
			ss, ok := req.GetSession().(*mcp.ServerSession)
			switch {
			case ok && canElicit(ss):
				// The dialog shows text only, and the Owner can take minutes.
				pre.pictures = nil
				if err := elicit(ctx, ss, pre.text); err != nil {
					return failed(err), nil
				}
				return next(context.WithValue(ctx, approvedKey{}, pre.pin), method, req)
			case approvals != nil:
				res, err := approvals.submit(ctx, g.Client, t, pre, p.Arguments)
				if err != nil {
					return failed(err), nil
				}
				return res, nil
			}
			return failed(&tools.Error{Code: tools.CodeNotApproved, Msg: "this MCP client cannot ask the Owner for an Approval, and the server has no other way to ask"}), nil
		}
	}
}

func canElicit(ss *mcp.ServerSession) bool {
	p := ss.InitializeParams()
	if p == nil || p.Capabilities == nil || p.Capabilities.Elicitation == nil {
		return false
	}
	// A client from before the modes sends an empty capability and means form.
	c := p.Capabilities.Elicitation
	return c.Form != nil || c.URL == nil
}

// elicit returns nil only when the Owner accepts text.
func elicit(ctx context.Context, ss *mcp.ServerSession, text string) error {
	ctx, cancel := context.WithTimeout(ctx, elicitWait)
	defer cancel()
	res, err := ss.Elicit(ctx, &mcp.ElicitParams{
		Message:         text,
		RequestedSchema: json.RawMessage(`{"type":"object","properties":{}}`),
	})
	switch {
	case err != nil:
		return &tools.Error{Code: tools.CodeNotApproved, Msg: "the Owner gave no answer", Err: err}
	case res.Action == "accept":
		return nil
	case res.Action == "decline":
		return &tools.Error{Code: tools.CodeNotApproved, Msg: "the Owner rejected this write; do not try it again unless they ask"}
	}
	return &tools.Error{Code: tools.CodeNotApproved, Msg: "the Owner closed the question without an answer"}
}

func failed(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
}

// logWrite records the end of an Approval without the content of the write.
func logWrite(ctx context.Context, logger *slog.Logger, msg, client, tool, account, id string, err error) {
	attrs := []slog.Attr{slog.String("client", client), slog.String("tool", tool), slog.String("account", account), slog.String("id", id)}
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelWarn
		attrs = append(attrs, slog.String("error", err.Error()))
		if cause := errors.Unwrap(err); cause != nil {
			attrs = append(attrs, slog.String("cause", cause.Error()))
		}
	}
	logger.LogAttrs(ctx, level, msg, attrs...)
}

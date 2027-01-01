// Package server serves MCP to the configured Clients.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool is one MCP tool and the function that adds it to the server of one
// Client. Add gets that Client's grant, so the handler can resolve accounts.
type Tool struct {
	access.Tool
	Add func(s *mcp.Server, g *access.Grant)

	// preview and run are set when the tool needs an Approval. run is the call
	// without an MCP session, after an Approval that came later. It gets the pin
	// of that preview.
	preview func(ctx context.Context, g *access.Grant, args json.RawMessage) (preview, error)
	run     func(ctx context.Context, g *access.Grant, args, pin json.RawMessage) (any, error)
}

// NewMCPHandler returns the handler for /mcp: bearer auth, then one
// *mcp.Server per Client with only the tools its grant allows. approvals takes
// the Write actions of a Client that cannot ask the Owner; nil refuses them.
func NewMCPHandler(clients []config.Client, tools []Tool, approvals *Approvals) (http.Handler, error) {
	reg, err := newRegistry(tools)
	if err != nil {
		return nil, err
	}
	verifier, err := access.NewVerifier(clients)
	if err != nil {
		return nil, err
	}

	servers := make(map[string]*mcp.Server, len(clients))
	for _, c := range clients {
		if err := checkWrites(c, reg); err != nil {
			return nil, fmt.Errorf("client %q: %w", c.Name, err)
		}
		servers[c.Name] = newClientServer(c, tools, reg, nil, approvals)
	}

	// getServer runs only when a session starts. go-sdk then binds the session
	// to TokenInfo.UserID and refuses it with any other Client's token.
	mcpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		ti := auth.TokenInfoFromContext(r.Context())
		if ti == nil {
			return nil
		}
		return servers[ti.UserID]
	}, nil)
	return auth.RequireBearerToken(verifier, nil)(mcpHandler), nil
}

func newRegistry(tools []Tool) (*access.Registry, error) {
	infos := make([]access.Tool, len(tools))
	for i, t := range tools {
		infos[i] = t.Tool
	}
	return access.NewRegistry(infos...)
}

// checkWrites refuses a writes entry that can never take effect.
func checkWrites(c config.Client, reg *access.Registry) error {
	for a, names := range c.Writes {
		for _, name := range names {
			t, ok := reg.Lookup(name)
			switch {
			case !ok || !t.NeedsApproval || t.Platform != a.Platform || a.Anonymous():
				return fmt.Errorf("writes: %s is no tool that writes as account %s", name, a)
			case !slices.Contains(c.Toolsets, t.Toolset):
				return fmt.Errorf("writes: %s needs Toolset %s", name, t.Toolset)
			}
		}
	}
	return nil
}

// newClientServer returns the server of c with only the tools its grant
// allows. Every tool call runs through guard, if there is one.
func newClientServer(c config.Client, tools []Tool, reg *access.Registry, guard Guard, approvals *Approvals) *mcp.Server {
	g := access.NewGrant(c)
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp", Version: "dev"}, nil)
	for _, t := range tools {
		if g.AllowsTool(t.Tool) {
			t.Add(s, g)
		}
	}
	if approvals != nil && len(c.Writes) > 0 {
		approvals.addStatusTool(s, c.Name)
	}
	// The one added last runs first: the wait for an Approval must not hold the
	// guard.
	s.AddReceivingMiddleware(refuseOutsideToolset(reg, g))
	if guard != nil {
		s.AddReceivingMiddleware(guardCalls(reg, guard))
	}
	s.AddReceivingMiddleware(approveWrites(tools, g, guard, approvals))
	return s
}

// Guard runs call, which is one tool call on platform. An error of its own
// replaces the result of the tool.
type Guard func(ctx context.Context, platform string, call func(ctx context.Context) error) error

// NewLocalServer returns the MCP server of one local user, who may use every
// Read tool on accounts, and with write also every tool that needs an Approval.
// Every tool call runs through guard.
func NewLocalServer(accounts []config.AccountRef, tools []Tool, write bool, guard Guard) (*mcp.Server, error) {
	reg, err := newRegistry(tools)
	if err != nil {
		return nil, err
	}
	c := config.Client{Name: "local", Accounts: accounts, Toolsets: []string{"read", "dm"}}
	if write {
		c.Toolsets = append(c.Toolsets, "publish")
		c.Writes = map[config.AccountRef][]string{}
		for _, a := range accounts {
			for _, t := range tools {
				if t.NeedsApproval && t.Platform == a.Platform {
					c.Writes[a] = append(c.Writes[a], t.Name)
				}
			}
		}
	}
	return newClientServer(c, tools, reg, guard, nil), nil
}

func guardCalls(reg *access.Registry, guard Guard) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok {
				return next(ctx, method, req)
			}
			t, known := reg.Lookup(p.Name)
			if !known {
				return next(ctx, method, req)
			}
			var res mcp.Result
			var callErr error
			if err := guard(ctx, t.Platform, func(ctx context.Context) error {
				res, callErr = next(ctx, method, req)
				return nil
			}); err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil
			}
			return res, callErr
		}
	}
}

// codeArgumentErrors gives invalid_argument to a failed result without a code.
// Tool handlers always return coded errors, so such a result is go-sdk's
// refusal of the arguments.
func codeArgumentErrors(res mcp.Result) {
	r, ok := res.(*mcp.CallToolResult)
	if !ok || !r.IsError {
		return
	}
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok && !tools.HasCode(t.Text) {
			t.Text = tools.CodeInvalidArgument + ": " + t.Text
		}
	}
}

// refuseOutsideToolset answers a call to a known tool whose Toolset the
// Client lacks with outside_grant, instead of the SDK's unknown-tool error.
func refuseOutsideToolset(reg *access.Registry, g *access.Grant) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			p, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok {
				return next(ctx, method, req)
			}
			if t, known := reg.Lookup(p.Name); known && !g.AllowsToolset(t.Toolset) {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: access.OutsideToolset(t).Error()}},
				}, nil
			}
			res, err := next(ctx, method, req)
			codeArgumentErrors(res)
			return res, err
		}
	}
}

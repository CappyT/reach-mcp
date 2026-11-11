// Package server serves MCP to the configured Clients.
package server

import (
	"context"
	"net/http"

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
}

// NewMCPHandler returns the handler for /mcp: bearer auth, then one
// *mcp.Server per Client with only the tools its grant allows.
func NewMCPHandler(clients []config.Client, tools []Tool) (http.Handler, error) {
	infos := make([]access.Tool, len(tools))
	for i, t := range tools {
		infos[i] = t.Tool
	}
	reg, err := access.NewRegistry(infos...)
	if err != nil {
		return nil, err
	}
	verifier, err := access.NewVerifier(clients)
	if err != nil {
		return nil, err
	}

	servers := make(map[string]*mcp.Server, len(clients))
	for _, c := range clients {
		g := access.NewGrant(c)
		s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp", Version: "dev"}, nil)
		for _, t := range tools {
			if g.AllowsTool(t.Tool) {
				t.Add(s, g)
			}
		}
		s.AddReceivingMiddleware(refuseOutsideToolset(reg, g))
		servers[c.Name] = s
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

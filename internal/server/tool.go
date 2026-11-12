package server

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"time"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolSpec describes one tool for AddTool. Write sets the Write flag of the
// registry entry, and ReadOnlyHint is its opposite. Destructive and Idempotent
// apply to a Write tool only. Shape, when not nil, edits the tool before it is
// added: enums, bounds, or a hand-written output schema for a type that
// jsonschema cannot infer. Logger receives the warning for an error that no
// branch knows; a nil Logger selects slog.Default().
type ToolSpec struct {
	Name, Description, Platform, Toolset string
	Write, Destructive, Idempotent       bool
	Shape                                func(*mcp.Tool)
	Logger                               *slog.Logger
}

// Call is what a tool handler learns from the Client's grant: the Client and
// the Account that the call runs as.
type Call struct{ Client, Account string }

// AccountArg is the constraint of every tool's argument struct.
type AccountArg interface{ AccountName() string }

// AddTool returns the tool of spec. Each call runs under deadline, resolves
// its Account from the grant, and maps a handler error with ToolError and
// mapErr.
func AddTool[In AccountArg, Out any](spec ToolSpec, deadline time.Duration,
	mapErr func(ctx context.Context, account string, err error) error,
	h func(ctx context.Context, c Call, in In) (Out, error)) Tool {
	tool := access.Tool{Name: spec.Name, Platform: spec.Platform, Toolset: spec.Toolset, Write: spec.Write}
	return Tool{
		Tool: tool,
		Add: func(s *mcp.Server, g *access.Grant) {
			ann := &mcp.ToolAnnotations{ReadOnlyHint: !spec.Write, OpenWorldHint: new(true)}
			if spec.Write {
				ann.DestructiveHint = new(spec.Destructive)
				ann.IdempotentHint = spec.Idempotent
			}
			t := &mcp.Tool{Name: spec.Name, Description: spec.Description, Annotations: ann}
			if spec.Shape != nil {
				spec.Shape(t)
			}
			mcp.AddTool(s, t, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
				var zero Out
				ctx, cancel := context.WithTimeout(ctx, deadline)
				defer cancel()
				account, err := g.ResolveAccount(spec.Platform, in.AccountName())
				if err != nil {
					return nil, zero, err
				}
				out, err := h(ctx, Call{Client: g.Client, Account: account}, in)
				if err != nil {
					return nil, zero, ToolError(ctx, spec.Logger, spec.Platform, account, err, mapErr)
				}
				return nil, out, nil
			})
		},
	}
}

// ToolError gives the error of a tool call its code, as design.md ("Errors
// and results") defines. The text never holds a response body. The order is:
// errors that already carry a code, then mapErr, which returns nil for an
// error it does not know (a nil mapErr knows none), then the budget wait and the call deadline, then an
// upstream error with a warning log line.
func ToolError(ctx context.Context, logger *slog.Logger, platform, account string, err error,
	mapErr func(ctx context.Context, account string, err error) error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*tools.Error](err); ok {
		return err
	}
	if _, ok := errors.AsType[*throttle.RateLimitedError](err); ok {
		return err
	}
	if errors.Is(err, access.ErrOutsideGrant) {
		return err
	}
	if mapErr != nil {
		if mapped := mapErr(ctx, account, err); mapped != nil {
			return mapped
		}
	}
	if errors.Is(err, throttle.ErrBudgetWait) {
		return &tools.Error{Code: tools.CodeRateLimited, Msg: "the call deadline ended while the account waited for request budget", Err: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: platform + " did not answer before the call deadline", Err: err}
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.LogAttrs(ctx, slog.LevelWarn, platform+" call failed",
		slog.String("account", account), slog.String("error", err.Error()))
	return &tools.Error{Code: tools.CodeUpstream, Msg: platform + " call failed", Err: err}
}

// SchemaFor returns the inferred JSON schema of T, for a Shape function to
// edit. T is a type of this program, so a failure is a bug.
func SchemaFor[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic("server: schema of " + reflect.TypeFor[T]().String() + ": " + err.Error())
	}
	return s
}

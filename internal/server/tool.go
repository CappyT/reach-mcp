package server

import (
	"context"
	"encoding/json"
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

// ToolSpec describes one tool for AddTool or AddWriteTool, which sets the Write
// flag of the registry entry. Destructive and Idempotent apply to a Write tool
// only. Public is the flag of the registry entry. Shape, when not nil, edits
// the tool before it is added: enums, bounds, or a hand-written output schema
// for a type that jsonschema cannot infer. Logger receives the warning for an
// error that no branch knows; a nil Logger selects slog.Default().
type ToolSpec struct {
	Name, Description, Platform, Toolset string
	Destructive, Idempotent, Public      bool
	Shape                                func(*mcp.Tool)
	Logger                               *slog.Logger
}

// tool returns the MCP tool of the spec.
func (spec ToolSpec) tool(write bool) *mcp.Tool {
	ann := &mcp.ToolAnnotations{ReadOnlyHint: !write, OpenWorldHint: new(true)}
	if write {
		ann.DestructiveHint = new(spec.Destructive)
		ann.IdempotentHint = spec.Idempotent
	}
	t := &mcp.Tool{Name: spec.Name, Description: spec.Description, Annotations: ann}
	if spec.Shape != nil {
		spec.Shape(t)
	}
	return t
}

// Call is what a tool handler learns from the Client's grant: the Client and
// the Account that the call runs as.
type Call struct{ Client, Account string }

// AccountArg is the constraint of every tool's argument struct.
type AccountArg interface{ AccountName() string }

// MapError gives an error of a Platform its code. It returns nil for an error
// it does not know.
type MapError = func(ctx context.Context, account string, err error) error

// AddTool returns the Read tool of spec. Each call runs under deadline,
// resolves its Account from the grant, and maps a handler error with ToolError
// and mapErr.
func AddTool[In AccountArg, Out any](spec ToolSpec, deadline time.Duration, mapErr MapError,
	h func(ctx context.Context, c Call, in In) (Out, error)) Tool {
	return addTool(spec, false, deadline, mapErr, h)
}

// AddUnattendedWriteTool returns the Write tool of spec, which runs without an
// Approval. It is for a dedicated Agent Account only.
func AddUnattendedWriteTool[In AccountArg, Out any](spec ToolSpec, deadline time.Duration, mapErr MapError,
	h func(ctx context.Context, c Call, in In) (Out, error)) Tool {
	return addTool(spec, true, deadline, mapErr, h)
}

func addTool[In AccountArg, Out any](spec ToolSpec, write bool, deadline time.Duration, mapErr MapError,
	h func(ctx context.Context, c Call, in In) (Out, error)) Tool {
	info := access.Tool{Name: spec.Name, Platform: spec.Platform, Toolset: spec.Toolset, Write: write, Public: spec.Public}
	f := frame{spec: spec, info: info, deadline: deadline, mapErr: mapErr}
	return Tool{
		Tool: info,
		Add: func(s *mcp.Server, g *access.Grant) {
			mcp.AddTool(s, spec.tool(write), func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
				out, err := runFrame(ctx, f, g, in, h)
				return nil, out, err
			})
		},
	}
}

// AddWriteTool returns the Write tool of spec, which runs only after an
// Approval of the Owner. describe checks the arguments and returns the text
// that the Owner approves: it must show everything that h then sends. When an
// argument can lead to something else after the Approval, such as a username or
// the address of a picture, use AddPinnedWriteTool.
func AddWriteTool[In AccountArg, Out any](spec ToolSpec, deadline time.Duration, mapErr MapError,
	describe func(ctx context.Context, c Call, in In) (string, error),
	h func(ctx context.Context, c Call, in In) (Out, error)) Tool {
	return addWriteTool(spec, deadline, mapErr,
		func(ctx context.Context, c Call, in In) (string, json.RawMessage, error) {
			text, err := describe(ctx, c, in)
			return text, nil, err
		},
		func(ctx context.Context, c Call, in In, _ json.RawMessage) (Out, error) { return h(ctx, c, in) })
}

// AddPinnedWriteTool is AddWriteTool for a write whose arguments name its target
// indirectly. describe also returns a pin: what the arguments lead to at that
// moment, such as the id behind a username. The server keeps the pin with the
// Approval, also across a restart, and h must act on the pin and not look the
// arguments up again. Pin is a struct that survives JSON. No Client sees it or
// can set it, and without it h does not run.
func AddPinnedWriteTool[In AccountArg, Pin, Out any](spec ToolSpec, deadline time.Duration, mapErr MapError,
	describe func(ctx context.Context, c Call, in In) (string, Pin, error),
	h func(ctx context.Context, c Call, in In, pin Pin) (Out, error)) Tool {
	return addWriteTool(spec, deadline, mapErr,
		func(ctx context.Context, c Call, in In) (string, json.RawMessage, error) {
			text, pin, err := describe(ctx, c, in)
			if err != nil {
				return "", nil, err
			}
			raw, err := json.Marshal(pin)
			return text, raw, err
		},
		func(ctx context.Context, c Call, in In, raw json.RawMessage) (Out, error) {
			var pin Pin
			if err := json.Unmarshal(raw, &pin); err != nil {
				var zero Out
				return zero, notPinned(err)
			}
			return h(ctx, c, in, pin)
		})
}

func addWriteTool[In AccountArg, Out any](spec ToolSpec, deadline time.Duration, mapErr MapError,
	describe func(ctx context.Context, c Call, in In) (string, json.RawMessage, error),
	h func(ctx context.Context, c Call, in In, pin json.RawMessage) (Out, error)) Tool {
	info := access.Tool{Name: spec.Name, Platform: spec.Platform, Toolset: spec.Toolset, Write: true, NeedsApproval: true}
	f := frame{spec: spec, info: info, deadline: deadline, mapErr: mapErr}
	t := spec.tool(true)
	if t.InputSchema == nil {
		t.InputSchema = SchemaFor[In]()
	}
	args, err := t.InputSchema.(*jsonschema.Schema).Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		panic("server: schema of " + spec.Name + ": " + err.Error())
	}
	run := func(ctx context.Context, g *access.Grant, in In, pin json.RawMessage) (any, error) {
		out, err := runFrame(ctx, f, g, in, func(ctx context.Context, c Call, in In) (Out, error) { return h(ctx, c, in, pin) })
		if err != nil {
			return nil, unansweredWrite(spec.Platform, err)
		}
		return out, nil
	}
	return Tool{
		Tool: info,
		// The output type is any, so the tool has no output schema: a call that
		// waits for an Approval answers with another shape.
		Add: func(s *mcp.Server, g *access.Grant) {
			mcp.AddTool(s, t, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
				pin, ok := approvedPin(ctx)
				if !ok {
					return nil, nil, &tools.Error{Code: tools.CodeNotApproved, Msg: "no Approval for this call"}
				}
				out, err := run(ctx, g, in, pin)
				return nil, out, err
			})
		},
		preview: func(ctx context.Context, g *access.Grant, raw json.RawMessage) (preview, error) {
			in, err := decodeArgs[In](args, raw)
			if err != nil {
				return preview{}, err
			}
			return runFrame(ctx, f, g, in, func(ctx context.Context, c Call, in In) (preview, error) {
				var pictures [][]byte
				text, pin, err := describe(context.WithValue(ctx, picturesKey{}, &pictures), c, in)
				return preview{account: c.Account, text: spec.Platform + "/" + c.Account + ": " + tools.Visible(text), pin: pin, pictures: pictures}, err
			})
		},
		run: func(ctx context.Context, g *access.Grant, raw, pin json.RawMessage) (any, error) {
			in, err := decodeArgs[In](args, raw)
			if err != nil {
				return nil, err
			}
			return run(ctx, g, in, pin)
		},
	}
}

// preview is what the Owner sees of a Write action before the Approval. pin is
// the target behind the text, and nil for a tool without one. pictures holds the
// JPEG files of the write, in order.
type preview struct {
	account, text string
	pin           json.RawMessage
	pictures      [][]byte
}

// frame is what every call of one tool shares.
type frame struct {
	spec     ToolSpec
	info     access.Tool
	deadline time.Duration
	mapErr   MapError
}

func runFrame[In AccountArg, Out any](ctx context.Context, f frame, g *access.Grant, in In,
	h func(ctx context.Context, c Call, in In) (Out, error)) (Out, error) {
	var zero Out
	ctx, cancel := context.WithTimeout(ctx, f.deadline)
	defer cancel()
	account, err := g.AccountFor(f.info, in.AccountName())
	if err != nil {
		return zero, err
	}
	if err := g.CheckAccount(f.info, account); err != nil {
		return zero, err
	}
	out, err := h(ctx, Call{Client: g.Client, Account: account}, in)
	if err != nil {
		return zero, ToolError(ctx, f.spec.Logger, f.spec.Platform, account, err, f.mapErr)
	}
	return out, nil
}

// decodeArgs checks raw against the input schema, as go-sdk does for a call.
func decodeArgs[In any](schema *jsonschema.Resolved, raw json.RawMessage) (In, error) {
	var in In
	args := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return in, tools.Invalid(err.Error())
		}
	}
	if err := schema.ApplyDefaults(&args); err != nil {
		return in, tools.Invalid(err.Error())
	}
	if err := schema.Validate(args); err != nil {
		return in, tools.Invalid(err.Error())
	}
	full, err := json.Marshal(args)
	if err == nil {
		err = json.Unmarshal(full, &in)
	}
	if err != nil {
		return in, tools.Invalid(err.Error())
	}
	return in, nil
}

// unansweredWrite warns that a write which got no answer may have happened.
func unansweredWrite(platform string, err error) error {
	_, lost := errors.AsType[*unknownError](err)
	if (lost || errors.Is(err, context.DeadlineExceeded)) && !errors.Is(err, throttle.ErrBudgetWait) {
		if _, ok := errors.AsType[*beforeWrite](err); ok {
			return &tools.Error{Code: tools.CodeUpstream, Msg: platform + " did not answer a read before the write, and nothing was written: a retry is safe", Err: err}
		}
		return &tools.Error{Code: tools.CodeUpstream, Msg: platform + " did not answer: the write may have happened, so check before a retry", Err: err}
	}
	return err
}

// ToolError gives the error of a tool call its code. The text
// never holds a response body. The order is:
// errors that already carry a code, then mapErr, which returns nil for an
// error it does not know (a nil mapErr knows none), then the budget wait and the call deadline, then an
// upstream error with a warning log line.
func ToolError(ctx context.Context, logger *slog.Logger, platform, account string, err error,
	mapErr MapError) error {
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
	return &tools.Error{Code: tools.CodeUpstream, Msg: platform + " call failed", Err: &unknownError{err}}
}

// unknownError marks an error that is no answer of the Platform, such as a
// connection that broke.
type unknownError struct{ error }

func (e *unknownError) Unwrap() error { return e.error }

// SchemaFor returns the inferred JSON schema of T, for a Shape function to
// edit. T is a type of this program, so a failure is a bug.
func SchemaFor[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic("server: schema of " + reflect.TypeFor[T]().String() + ": " + err.Error())
	}
	return s
}

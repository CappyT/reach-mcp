package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const prefixMessage = "prefix must be 1 to 64 letters, digits or underscores, not starting with an underscore"

const quotaMessage = "masked address quota reached; disabled addresses still count. The Owner removes old ones in the Stalwart WebUI."

// methodFailure names the JMAP method of a method error, so that mapError can
// say which permission the API key lacks.
type methodFailure struct {
	Method string
	Err    *jmap.MethodError
}

func (e *methodFailure) Error() string { return e.Method + ": " + e.Err.Error() }
func (e *methodFailure) Unwrap() error { return e.Err }

// inMethod wraps a method error with the name of the method that failed. Any
// other error passes unchanged.
func inMethod(method string, err error) error {
	if me, ok := errors.AsType[*jmap.MethodError](err); ok {
		return &methodFailure{Method: method, Err: me}
	}
	return err
}

// needsKey is the refusal of a call on an Account whose API key Stalwart
// rejected.
func needsKey(account string, cause error) error {
	return &tools.Error{Code: tools.CodeNeedsImport, Msg: fmt.Sprintf("mail account %q needs a new API key", account), Err: cause}
}

// rejectedError returns the refusal for a marked Account, and nil for any
// other.
func (ac *account) rejectedError() error {
	if ac.rejected.Load() == nil {
		return nil
	}
	return needsKey(ac.name, nil)
}

// markRejected sets the rejected-key mark, which lasts until the process ends,
// and logs the transition once.
func (a *Adapter) markRejected(ctx context.Context, ac *account) {
	now := a.now()
	if ac.rejected.CompareAndSwap(nil, &now) {
		a.logger.LogAttrs(ctx, slog.LevelError, "mail api key rejected", slog.String("account", ac.name))
	}
}

// mapError holds the mail branches of the error table in design.md. It
// returns nil for an error it does not know. A 429 never reaches it: the
// throttle turns it into a hold first.
func (a *Adapter) mapError(_ context.Context, account string, err error) error {
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	if errors.Is(err, jmap.ErrUnauthorized) {
		return needsKey(account, err)
	}
	if le, ok := errors.AsType[*jmap.LimitError](err); ok {
		if le.Limit == "maxConcurrentRequests" {
			return coded(tools.CodeRateLimited, "stalwart refused a concurrent request, retry")
		}
		return coded(tools.CodeInternal, err.Error())
	}
	if errors.Is(err, jmap.ErrForeignAPIURL) || errors.Is(err, jmap.ErrTooLarge) {
		return coded(tools.CodeInternal, err.Error())
	}
	if he, ok := errors.AsType[*jmap.HTTPError](err); ok {
		return coded(tools.CodeUpstream, fmt.Sprintf("stalwart answered HTTP %d", he.Status))
	}
	if me, ok := errors.AsType[*jmap.MethodError](err); ok {
		switch me.Type {
		case "anchorNotFound":
			return coded(tools.CodeInvalidArgument, "page token expired, start the search again")
		case "forbidden":
			method := "a method"
			if mf, ok := errors.AsType[*methodFailure](err); ok {
				method = mf.Method
			}
			return coded(tools.CodeInternal, "the API key lacks a permission for "+method)
		}
		return coded(tools.CodeUpstream, typeAndDescription(me.Type, me.Description))
	}
	if errors.Is(err, stalwart.ErrOverQuota) {
		return coded(tools.CodeUpstream, quotaMessage)
	}
	if se, ok := errors.AsType[*stalwart.SetError](err); ok {
		if se.Type == "invalidProperties" && slices.Contains(se.Properties, "emailPrefix") {
			return coded(tools.CodeInvalidArgument, prefixMessage)
		}
		return coded(tools.CodeUpstream, typeAndDescription(se.Type, se.Description))
	}
	return nil
}

func typeAndDescription(typ, description string) string {
	if description == "" {
		return typ
	}
	return typ + ": " + description
}

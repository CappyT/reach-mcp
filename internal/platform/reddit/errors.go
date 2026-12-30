package reddit

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/matrix"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// toolError gives the error of a tool call its code. The text never holds a response body.
func (a *Adapter) toolError(ctx context.Context, account string, err error) error {
	return server.ToolError(ctx, a.logger, platform, account, err, a.mapError)
}

// mapError holds the Reddit branches of toolError. It returns nil for an
// error it does not know.
func (a *Adapter) mapError(ctx context.Context, account string, err error) error {
	if nf, ok := errors.AsType[*model.NotFoundError](err); ok {
		return &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("%s %q not found", nf.Kind, nf.Name), Err: err}
	}
	if un, ok := errors.AsType[*model.UnavailableError](err); ok {
		return &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("%s %q is unavailable", un.Kind, un.Name), Err: err}
	}
	if IsRateLimited(err) {
		return &tools.Error{Code: tools.CodeRateLimited, Msg: "reddit rate limited the account", Err: err}
	}
	// The budget wait and the call deadline come before the branches below.
	if errors.Is(err, throttle.ErrBudgetWait) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	if refused, ok := errors.AsType[*model.MutationError](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "reddit refused the write: " + cmp.Or(strings.Join(refused.Messages, "; "), "no reason given"), Err: err}
	}
	if chat, ok := errors.AsType[*matrix.Error](err); ok {
		switch chat.Code {
		case "M_FORBIDDEN", "M_NOT_FOUND":
			return &tools.Error{Code: tools.CodeNotFound, Msg: "the Account has no such conversation, or cannot write in it", Err: err}
		}
		return &tools.Error{Code: tools.CodeUpstream, Msg: fmt.Sprintf("reddit chat answered HTTP %d", chat.Status), Err: err}
	}
	if gqlErrs, ok := errors.AsType[*gql.Errors](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "reddit: " + graphQLMessages(*gqlErrs), Err: err}
	}
	if httpErr, ok := errors.AsType[*gql.HTTPError](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: fmt.Sprintf("reddit answered HTTP %d", httpErr.Status), Err: err}
	}
	if _, ok := errors.AsType[*gql.MissingVariablesError](err); ok {
		a.logger.LogAttrs(ctx, slog.LevelError, "reddit operation built without its variables",
			slog.String("account", account), slog.String("error", err.Error()))
		return &tools.Error{Code: tools.CodeInternal, Msg: "reddit operation built wrong", Err: err}
	}
	return nil
}

// graphQLMessages joins the messages of a GraphQL errors array, without the
// extensions, which can echo request data.
func graphQLMessages(errs gql.Errors) string {
	msgs := make([]string, 0, len(errs))
	for _, e := range errs {
		msgs = append(msgs, e.Message)
	}
	if len(msgs) == 0 {
		return "empty error list"
	}
	return strings.Join(msgs, "; ")
}

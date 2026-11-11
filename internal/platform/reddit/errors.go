package reddit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// toolError gives the error of a tool call its code, as design.md ("Errors
// and results") defines. The text never holds a response body.
func (a *Adapter) toolError(ctx context.Context, account string, err error) error {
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
	if nf, ok := errors.AsType[*model.NotFoundError](err); ok {
		return &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("%s %q not found", nf.Kind, nf.Name), Err: err}
	}
	if un, ok := errors.AsType[*model.UnavailableError](err); ok {
		return &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("%s %q is unavailable", un.Kind, un.Name), Err: err}
	}
	if IsRateLimited(err) {
		return &tools.Error{Code: tools.CodeRateLimited, Msg: "reddit rate limited the account", Err: err}
	}
	if errors.Is(err, throttle.ErrBudgetWait) {
		return &tools.Error{Code: tools.CodeRateLimited, Msg: "the call deadline ended while the account waited for request budget", Err: err}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "reddit did not answer before the call deadline", Err: err}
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
	a.logger.LogAttrs(ctx, slog.LevelWarn, "reddit call failed",
		slog.String("account", account), slog.String("error", err.Error()))
	return &tools.Error{Code: tools.CodeUpstream, Msg: "reddit call failed", Err: err}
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

package instagram

import (
	"context"
	"errors"
	"fmt"

	"github.com/CappyT/go-instagram/api"
	"github.com/CappyT/go-instagram/graphql"
	"github.com/CappyT/go-instagram/insights"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// callError is the error of one go-instagram function.
type callError struct {
	op  string
	err error
}

func (e *callError) Error() string { return e.op + ": " + e.err.Error() }
func (e *callError) Unwrap() error { return e.err }

// mapError holds the Instagram branches of the error table. It returns nil for
// an error it does not know. A refused session and a rate limit never reach
// it: call.do handles them.
func (a *Adapter) mapError(_ context.Context, account string, err error) error {
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	switch {
	case errors.Is(err, api.ErrPrivate):
		return coded(tools.CodeUnavailable, fmt.Sprintf("the instagram user is private, and account %q does not follow them", account))
	case errors.Is(err, api.ErrNotFound):
		return coded(tools.CodeNotFound, fmt.Sprintf("instagram has nothing under this reference, or hides it from account %q", account))
	case errors.Is(err, insights.ErrNoData):
		return coded(tools.CodeUnavailable, fmt.Sprintf("instagram has no analytics for account %q: only the Account's own posts have them, and the Account must be a business or creator account", account))
	}
	if ge, ok := errors.AsType[*graphql.Error](err); ok {
		return coded(tools.CodeUpstream, "instagram: "+ge.Error())
	}
	if status := httpStatus(err); status != 0 {
		return coded(tools.CodeUpstream, fmt.Sprintf("instagram answered HTTP %d", status))
	}
	return nil
}

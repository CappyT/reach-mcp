package linkedin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/CappyT/go-linkedin/analytics"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/transport"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// The go-linkedin functions whose errors mapError tells apart by name.
const (
	opPost         = "feed.Post"
	opPostStats    = "analytics.Post"
	opDemographics = "analytics.Demographics"
)

// callError is the error of one go-linkedin function.
type callError struct {
	op  string
	err error
}

func (e *callError) Error() string { return e.op + ": " + e.err.Error() }
func (e *callError) Unwrap() error { return e.err }

// readsEntity reports whether op reads one entity that the caller names, so
// that no data means that the entity is out of reach.
func readsEntity(op string) bool {
	switch op {
	case opPost, opPostStats, opDemographics:
		return true
	}
	return strings.HasPrefix(op, "profile.") || strings.HasPrefix(op, "social.")
}

// mapError holds the LinkedIn branches of the error table in design.md. It
// returns nil for an error it does not know. A refused session and a rate limit
// never reach it: call.do handles them.
func (a *Adapter) mapError(ctx context.Context, account string, err error) error {
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	var op string
	if ce, ok := errors.AsType[*callError](err); ok {
		op = ce.op
	}
	switch {
	case errors.Is(err, transport.ErrNotFound) && readsEntity(op):
		return coded(tools.CodeNotFound, fmt.Sprintf("linkedin has nothing under this reference, or hides it from account %q", account))
	case errors.Is(err, transport.ErrNotFound):
		return coded(tools.CodeUpstream, "linkedin sent no data")
	case errors.Is(err, analytics.ErrUnavailable):
		return coded(tools.CodeUnavailable, fmt.Sprintf("linkedin has no analytics of this post for account %q: only the Account's own posts have them, and a repost without a comment has none", account))
	case errors.Is(err, gql.ErrUnknownOperation):
		a.logger.LogAttrs(ctx, slog.LevelError, "linkedin retired a query id: go-linkedin needs the ids of a newer app",
			slog.String("account", account), slog.String("op", op), slog.String("error", err.Error()))
		return coded(tools.CodeInternal, "linkedin retired the query id of "+op)
	}
	if ge, ok := errors.AsType[gql.GraphQLError](err); ok {
		status := ge.Extensions.Status
		if status == http.StatusInternalServerError && (op == opPost || op == opPostStats) {
			return coded(tools.CodeUpstream, "linkedin answered status 500 for the post: it does not exist, or LinkedIn failed")
		}
		return coded(tools.CodeUpstream, fmt.Sprintf("linkedin: %s (status %d)", ge.Message, status))
	}
	if status := httpStatus(err); status != 0 {
		return coded(tools.CodeUpstream, fmt.Sprintf("linkedin answered HTTP %d", status))
	}
	return nil
}

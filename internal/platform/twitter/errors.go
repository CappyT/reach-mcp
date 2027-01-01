package twitter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/CappyT/go-twitter/api"
	"github.com/CappyT/go-twitter/txid"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const outdatedMsg = "x changed its format: go-twitter needs an update"

// callError is the error of one go-twitter function.
type callError struct {
	op  string
	err error
}

func (e *callError) Error() string { return e.op + ": " + e.err.Error() }
func (e *callError) Unwrap() error { return e.err }

func isOutdated(err error) bool {
	return errors.Is(err, api.ErrOutdated) || errors.Is(err, api.ErrLayout) || errors.Is(err, txid.ErrLayout)
}

// The go-twitter functions that the error table tells apart.
const (
	opMe           = "users.Me"
	opProfile      = "users.ByHandle"
	opUserPosts    = "posts.ByUser"
	opPost         = "posts.Get"
	opConversation = "posts.Conversation"
	opMessages     = "direct.Messages"
	opPostStats    = "analytics.Post"
	opAccountStats = "analytics.Account"
	opSend         = "direct.Send"
	opPublish      = "posts.Create"
	opRepost       = "posts.Repost"
	opDeletePost   = "posts.Delete"
	opEditProfile  = "users.EditProfile"
)

var writeOps = map[string]bool{
	opSend: true, opPublish: true, opRepost: true, opDeletePost: true, opEditProfile: true,
}

// namedOps act on one thing that the caller named. Only for them does an empty
// answer mean that the thing does not exist.
var namedOps = map[string]bool{
	opProfile: true, opUserPosts: true, opPost: true, opConversation: true, opMessages: true, opPostStats: true,
	opPublish: true, opRepost: true, opDeletePost: true, opSend: true,
}

// forbidden explains a refusal of the functions where the general text would
// mislead.
var forbidden = map[string]string{
	opPostStats:    "x has no analytics of this post for account %q: only the Account's own posts have them",
	opAccountStats: "x sent no analytics for account %q",
}

// mapError holds the X branches of the error table. It returns nil for an error
// it does not know. A refused session and a rate limit never reach it: call.do
// handles them.
func (a *Adapter) mapError(ctx context.Context, account string, err error) error {
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	var op string
	if ce, ok := errors.AsType[*callError](err); ok {
		op = ce.op
	}
	switch {
	case isOutdated(err):
		a.logger.LogAttrs(ctx, slog.LevelError, "go-twitter needs an update",
			slog.String("account", account), slog.String("error", err.Error()))
		return coded(tools.CodeInternal, outdatedMsg)
	case errors.Is(err, api.ErrInvalidArgument):
		_, reason, _ := strings.Cut(err.Error(), api.ErrInvalidArgument.Error()+": ")
		return tools.Invalid(reason)
	case errors.Is(err, api.ErrEncryptedChat):
		return coded(tools.CodeUnavailable, encryptedMsg)
	case errors.Is(err, api.ErrNotFound) && namedOps[op]:
		return coded(tools.CodeNotFound, fmt.Sprintf("x has nothing under this reference, or hides it from account %q", account))
	case errors.Is(err, api.ErrNotFound):
		return coded(tools.CodeUpstream, "x sent no data")
	case errors.Is(err, api.ErrForbidden) && forbidden[op] != "":
		return coded(tools.CodeUnavailable, fmt.Sprintf(forbidden[op], account))
	case errors.Is(err, api.ErrForbidden):
		return coded(tools.CodeUnavailable, fmt.Sprintf("x does not allow this to account %q: the user is protected or blocks the Account, or the Account has no Premium", account))
	}
	apiErr, ok := errors.AsType[*api.Error](err)
	switch {
	case !ok:
		return nil
	case refusal(apiErr) != "":
		return coded(tools.CodeUpstream, "x: "+refusal(apiErr))
	case apiErr.StatusCode != http.StatusOK:
		return coded(tools.CodeUpstream, fmt.Sprintf("x answered HTTP %d", apiErr.StatusCode))
	}
	return nil
}

// refusal returns the reason that X names, or "".
func refusal(e *api.Error) string {
	for _, d := range e.Details {
		switch {
		case d.Message != "" && d.Code != 0:
			return fmt.Sprintf("%q (code %d)", d.Message, d.Code)
		case d.Message != "":
			return strconv.Quote(d.Message)
		case d.Code != 0:
			return fmt.Sprintf("code %d", d.Code)
		}
	}
	return ""
}

// notApproved refuses a write whose target is not the one that the Owner approved.
func notApproved(reason string) error {
	return &tools.Error{Code: tools.CodeNotApproved, Msg: reason + ": nothing was sent. Repeat the call to ask again"}
}

// codeCSRF reports a ct0 cookie that X replaced with this answer.
const codeCSRF = 353

// mapWriteError is mapError for a write. It returns nil when the write may have
// happened: the frame says so for an unknown error.
func (a *Adapter) mapWriteError(ctx context.Context, account string, err error) error {
	coded := func(msg string, cause error) error {
		return &tools.Error{Code: tools.CodeUpstream, Msg: msg, Err: cause}
	}
	if errors.Is(err, api.ErrNotSent) {
		if isOutdated(err) {
			return a.mapError(ctx, account, err)
		}
		a.logger.LogAttrs(ctx, slog.LevelWarn, "x write not sent",
			slog.String("account", account), slog.String("error", err.Error()))
		msg := "the request did not reach x, and nothing was written: a retry is safe"
		if apiErr, ok := errors.AsType[*api.Error](err); ok {
			msg = "x refused a step before the write, and nothing was written: " + cmp.Or(refusal(apiErr), fmt.Sprintf("HTTP %d", apiErr.StatusCode))
		}
		// The frame takes a wrapped context.DeadlineExceeded for a lost answer.
		return coded(msg, errors.New(err.Error()))
	}
	ce, ok := errors.AsType[*callError](err)
	if !ok {
		return a.mapError(ctx, account, err)
	}
	if !writeOps[ce.op] {
		if mapped := a.mapError(ctx, account, err); mapped != nil {
			return mapped
		}
		return coded("x did not answer a read before the write, and nothing was written: a retry is safe", errors.New(err.Error()))
	}
	if api.OutcomeUnknown(err) {
		return nil
	}
	apiErr, ok := errors.AsType[*api.Error](err)
	switch {
	case !ok:
		return a.mapError(ctx, account, err)
	case apiErr.Code() == codeCSRF:
		return coded("x replaced a cookie of the session, and nothing was written: a retry is safe", err)
	case errors.Is(err, api.ErrTooLong):
		return coded("x refused the post because it is too long: "+premiumNote, err)
	case errors.Is(err, api.ErrDuplicate):
		return coded("x refused: it repeats an earlier post or action of the Account", err)
	case isOutdated(err), errors.Is(err, api.ErrEncryptedChat), errors.Is(err, api.ErrNotFound):
		return a.mapError(ctx, account, err)
	}
	if reason := refusal(apiErr); reason != "" {
		return coded("x refused: "+reason, err)
	}
	return a.mapError(ctx, account, err)
}

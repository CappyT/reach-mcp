package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// callError is the error of one go-telegram function.
type callError struct {
	op  string
	err error
}

func (e *callError) Error() string { return e.op + ": " + e.err.Error() }
func (e *callError) Unwrap() error { return e.err }

// mapError holds the Telegram branches of the error table. It returns nil for
// an error it does not know. A refused session and a pause of the Account never
// reach it: call.do and the throttle handle them.
func (a *Adapter) mapError(_ context.Context, account string, err error) error {
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	if wait, ok := errors.AsType[*gotelegram.FloodWaitError](err); ok {
		return coded(tools.CodeRateLimited, fmt.Sprintf("this chat has slow mode: it takes the next message in %s. Other chats are not affected", wait.Wait))
	}
	if pace, ok := errors.AsType[*gotelegram.PaceError](err); ok {
		wait := (pace.Wait + time.Second - 1).Truncate(time.Second)
		return coded(tools.CodeRateLimited, fmt.Sprintf("account %q used up its requests: try again in %s", account, wait))
	}
	var name string
	if answer, ok := errors.AsType[*gotelegram.Error](err); ok {
		name = " (" + answer.Message + ")"
	}
	switch {
	case errors.Is(err, gotelegram.ErrInvalid):
		_, reason, _ := strings.Cut(err.Error(), gotelegram.ErrInvalid.Error()+": ")
		return coded(tools.CodeInvalidArgument, reason)
	case errors.Is(err, gotelegram.ErrTooLarge):
		return coded(tools.CodeInvalidArgument, "telegram takes a picture of at most 10 MB")
	case errors.Is(err, gotelegram.ErrAccountLimited):
		return coded(tools.CodeUnavailable, fmt.Sprintf("telegram limited account %q%s: the Owner checks it with @SpamBot in the app", account, name))
	case errors.Is(err, gotelegram.ErrUnknownChat):
		return coded(tools.CodeNotFound, fmt.Sprintf("account %q has not seen a chat with this id: find it with %s, or use its username", account, chatsTool))
	case errors.Is(err, gotelegram.ErrStatsUnavailable):
		return coded(tools.CodeUnavailable, fmt.Sprintf("telegram has no statistics of this channel for account %q: the Account must administer the channel, and the channel needs enough subscribers", account))
	case errors.Is(err, gotelegram.ErrNotOwn):
		return coded(tools.CodeUnavailable, fmt.Sprintf("account %q did not write this message, and it can change only its own", account))
	case errors.Is(err, gotelegram.ErrNotFound):
		return coded(tools.CodeNotFound, fmt.Sprintf("telegram has nothing under this reference, or hides it from account %q%s", account, name))
	case errors.Is(err, gotelegram.ErrForbidden):
		return coded(tools.CodeUnavailable, fmt.Sprintf("telegram does not permit this for account %q%s", account, name))
	case errors.Is(err, gotelegram.ErrClosed):
		return coded(tools.CodeUpstream, "telegram session replaced during the call; retry")
	case name != "":
		return coded(tools.CodeUpstream, "telegram refused the request"+name)
	}
	return nil
}

// mapWriteError is mapError for a write. go-telegram reports every write that
// may have happened as an UnknownOutcomeError, so nothing changed after any
// other error.
func (a *Adapter) mapWriteError(ctx context.Context, account string, err error) error {
	_, unknown := errors.AsType[*gotelegram.UnknownOutcomeError](err)
	if !unknown {
		if mapped := a.mapError(ctx, account, err); mapped != nil {
			return mapped
		}
	}
	if _, ok := errors.AsType[*callError](err); !ok {
		return nil
	}
	a.logger.LogAttrs(ctx, slog.LevelWarn, "telegram write failed", slog.String("account", account),
		slog.Bool("unknown_outcome", unknown), slog.String("error", err.Error()))
	// Without Err, because the server replaces the text of an error that wraps a
	// deadline.
	if unknown {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "the result of the write is unknown: it may have happened. Do not send it again before you check in the chat if it is there"}
	}
	return &tools.Error{Code: tools.CodeUpstream, Msg: "telegram call failed before the write: nothing changed"}
}

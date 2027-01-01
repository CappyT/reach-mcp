package youtube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// mapError holds the YouTube branches of the error table. It returns nil for an
// error it does not know. A refused session and a rate limit never reach it:
// call.do and the throttle handle them.
func (a *Adapter) mapError(_ context.Context, account string, err error) error {
	e, ok := errors.AsType[*goyoutube.Error](err)
	if !ok {
		return nil
	}
	coded := func(code, msg string) error { return &tools.Error{Code: code, Msg: msg, Err: err} }
	switch {
	case errors.Is(err, goyoutube.ErrInvalidReference):
		return coded(tools.CodeInvalidArgument, e.Message)
	case errors.Is(err, goyoutube.ErrStudioRefused):
		return coded(tools.CodeUnavailable, fmt.Sprintf("youtube studio refuses the session of account %q, so its analytics are not available", account))
	case errors.Is(err, goyoutube.ErrCommentsDisabled):
		return coded(tools.CodeUnavailable, "the comments of this video are turned off")
	case errors.Is(err, goyoutube.ErrNoTranscript):
		return coded(tools.CodeNotFound, e.Message)
	case errors.Is(err, goyoutube.ErrAttestation):
		return coded(tools.CodeUnavailable, "youtube gives this transcript only to its own player")
	case errors.Is(err, goyoutube.ErrNotEligible):
		return coded(tools.CodeUnavailable, fmt.Sprintf("the channel of account %q cannot create community posts", account))
	case errors.Is(err, goyoutube.ErrAccountNeeded):
		return coded(tools.CodeUnavailable, "youtube shows this to signed-in users only")
	case errors.Is(err, goyoutube.ErrNotFound):
		return coded(tools.CodeNotFound, "youtube has nothing under this reference")
	case errors.Is(err, goyoutube.ErrUnavailable):
		return coded(tools.CodeUnavailable, "the video is private, removed or restricted, or it does not exist")
	case errors.Is(err, goyoutube.ErrForbidden):
		return coded(tools.CodeUnavailable, fmt.Sprintf("youtube does not permit this for account %q", account))
	case errors.Is(err, goyoutube.ErrUnexpectedAnswer):
		return nil
	case e.StatusCode == http.StatusOK && e.Status != "":
		return coded(tools.CodeUpstream, "youtube refused the query: "+e.Status)
	case e.StatusCode != 0:
		return coded(tools.CodeUpstream, fmt.Sprintf("youtube answered HTTP %d", e.StatusCode))
	}
	return nil
}

// mapWriteError is mapError with the result of the write. go-youtube sends a
// write last and marks each unclear result, so after any other error of it
// nothing changed.
func (a *Adapter) mapWriteError(ctx context.Context, account string, err error) error {
	e, ok := errors.AsType[*goyoutube.Error](err)
	if !ok {
		return a.mapError(ctx, account, err)
	}
	unconfirmed := errors.Is(err, goyoutube.ErrUnconfirmed)
	if !unconfirmed {
		if errors.Is(err, goyoutube.ErrForbidden) && e.Message != "" {
			return &tools.Error{Code: tools.CodeUnavailable, Msg: "youtube refused: " + e.Message, Err: err}
		}
		if mapped := a.mapError(ctx, account, err); mapped != nil {
			return mapped
		}
	}
	a.logger.LogAttrs(ctx, slog.LevelWarn, "youtube write failed", slog.String("account", account),
		slog.Bool("unconfirmed", unconfirmed), slog.String("error", err.Error()))
	// Without Err, because the server replaces the text of an error that wraps a
	// deadline.
	if unconfirmed {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "the result of the write is unknown: it may have happened. Do not send it again before you check on youtube if it is there"}
	}
	return &tools.Error{Code: tools.CodeUpstream, Msg: "youtube call failed before the write: nothing changed"}
}

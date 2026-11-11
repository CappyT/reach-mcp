package reddit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/CappyT/go-reddit"
	"github.com/CappyT/go-reddit/auth"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// ImportAccount implements server.AccountAdmin. It stores cookie under name
// only when the cookie belongs to that Reddit user, and clears the dead flag.
// It returns the name as Reddit spells it.
func (s *Sessions) ImportAccount(ctx context.Context, name, cookie string) (string, error) {
	// The cookie is a secret before Reddit accepts it: an error may echo it.
	s.secret(cookieValue(cookie))
	sess, err := s.client.ImportSession(ctx, name, cookie)
	if mismatch, ok := errors.AsType[*reddit.AccountMismatchError](err); ok {
		return "", &server.AdminError{
			Status: http.StatusConflict,
			Msg:    fmt.Sprintf("the cookie belongs to reddit user %q, not %q", mismatch.CookieUser, mismatch.Account),
		}
	}
	saveFailed := errors.Is(err, store.ErrNotSaved)
	if err != nil && !saveFailed {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "reddit account import failed",
			slog.String("account", name), slog.String("error", err.Error()))
		return "", importError(ctx, err)
	}
	// go-reddit keeps a session whose save failed in memory, so it works
	// until a restart: the dead flag goes in either case.
	stored := name
	if sess != nil {
		stored = sess.Username()
	}
	s.imported(stored)
	if clearErr := s.db.ClearDead(ctx, platform, stored); clearErr != nil {
		return "", clearErr
	}
	if saveFailed {
		s.logger.LogAttrs(ctx, slog.LevelError, "reddit session state not saved",
			slog.String("account", stored), slog.String("error", err.Error()))
		return "", &CodeError{Code: CodeInternal, Msg: "session state not saved", Err: err}
	}
	return stored, nil
}

// importError gives a failed import a status and a reason without the
// response body.
func importError(ctx context.Context, err error) error {
	apiErr, isAPI := errors.AsType[*auth.APIError](err)
	switch {
	case deadReason(err) != "":
		msg := "reddit rejected the cookie: " + deadReason(err)
		if isAPI {
			msg = fmt.Sprintf("reddit rejected the cookie with HTTP %d %s", apiErr.Status, apiErr.Code)
		}
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: msg}
	case isAPI:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: fmt.Sprintf("reddit token mint failed with HTTP %d", apiErr.Status)}
	case ctx.Err() != nil:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "reddit import: " + ctx.Err().Error()}
	default:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "reddit unreachable or the user check failed"}
	}
}

// ListAccounts implements server.AccountAdmin.
func (s *Sessions) ListAccounts(ctx context.Context) ([]server.Account, error) {
	var saveFailedAt *time.Time
	if at := s.state.SaveFailedAt(); !at.IsZero() {
		saveFailedAt = new(at)
	}
	var out []server.Account
	for _, name := range s.client.Accounts(ctx) {
		since, err := s.db.DeadSince(ctx, platform, name)
		if err != nil {
			return nil, err
		}
		a := server.Account{Platform: platform, Name: name, SaveFailedAt: saveFailedAt}
		if !since.IsZero() {
			a.DeadSince = new(since)
		}
		out = append(out, a)
	}
	return out, nil
}

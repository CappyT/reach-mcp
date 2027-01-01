package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ImportAccount implements server.AccountAdmin. It stores the session of a line
// that go-telegram exported under the label name after one read with it, and
// clears the dead mark. A stored label takes only a session of the same user.
func (s *Sessions) ImportAccount(ctx context.Context, name, line string) (string, error) {
	if !config.ValidLabel(name) {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("account %q does not match [a-z0-9-]+", name)}
	}
	// The line is a secret before Telegram accepts it.
	s.addSecrets(strings.TrimSpace(line))

	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()
	done, err := s.using.alone(ctx)
	if err != nil {
		return "", &server.AdminError{Status: http.StatusServiceUnavailable, Msg: "telegram calls are still running: try the import again"}
	}
	defer done()
	err = s.throttle.Do(ctx, name, func(ctx context.Context) error {
		_, _, err := s.client.Import(ctx, name, line)
		return err
	})
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "telegram account import failed",
			slog.String("account", name), slog.String("error", err.Error()))
		return "", importError(ctx, err)
	}
	if err := s.status.Imported(ctx, name); err != nil {
		return "", err
	}
	return name, nil
}

// importError gives a failed import a status and a reason.
func importError(ctx context.Context, err error) error {
	if errors.Is(err, store.ErrNotSaved) {
		return &tools.Error{Code: tools.CodeInternal, Msg: "session state not saved", Err: err}
	}
	if limited, ok := errors.AsType[*throttle.RateLimitedError](err); ok {
		return &server.AdminError{Status: http.StatusServiceUnavailable, Msg: limited.Error()}
	}
	if mismatch, ok := errors.AsType[*gotelegram.AccountMismatchError](err); ok {
		return &server.AdminError{Status: http.StatusConflict, Msg: fmt.Sprintf("the session belongs to telegram user %d, and account %q holds another user", mismatch.Got.ID, mismatch.Account)}
	}
	if errors.Is(err, gotelegram.ErrSessionExpired) {
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "telegram rejected the session: log in again"}
	}
	if answer, ok := errors.AsType[*gotelegram.Error](err); ok {
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "telegram answered " + answer.Message}
	}
	if ctx.Err() != nil {
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "telegram import: " + ctx.Err().Error()}
	}
	if errors.Is(err, gotelegram.ErrBadLine) {
		return &server.AdminError{Status: http.StatusBadRequest, Msg: "the input is not a session line of go-telegram, a part of it is missing, or it names another user"}
	}
	return &server.AdminError{Status: http.StatusBadGateway, Msg: "telegram unreachable or the user check failed"}
}

// ListAccounts implements server.AccountAdmin.
func (s *Sessions) ListAccounts(ctx context.Context) ([]server.Account, error) {
	return s.status.Accounts(ctx, s.client.Accounts(), s.state.SaveFailedAt())
}

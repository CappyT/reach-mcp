package linkedin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	golinkedin "github.com/CappyT/go-linkedin"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ImportAccount implements server.AccountAdmin. It stores the li_at value in
// cookie under the label name after one read with it, and clears the dead mark.
// A stored label takes only cookies of the same member.
func (s *Sessions) ImportAccount(ctx context.Context, name, cookie string) (string, error) {
	// The cookie is a secret before LinkedIn accepts it: an error may echo it.
	liat := cookieValue(cookie)
	s.secret(liat)
	if !config.ValidLabel(name) {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("account %q does not match [a-z0-9-]+", name)}
	}
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()
	err := s.throttle.Do(ctx, name, func(ctx context.Context) error {
		_, _, err := s.client.ImportSession(ctx, name, liat, "")
		return err
	})
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "linkedin account import failed",
			slog.String("account", name), slog.String("error", err.Error()))
		return "", importError(ctx, err)
	}
	if err := s.status.Imported(ctx, name); err != nil {
		return "", err
	}
	return name, nil
}

// importError gives a failed import a status and a reason without the response
// body.
func importError(ctx context.Context, err error) error {
	if errors.Is(err, store.ErrNotSaved) {
		return &tools.Error{Code: tools.CodeInternal, Msg: "session state not saved", Err: err}
	}
	if limited, ok := errors.AsType[*throttle.RateLimitedError](err); ok {
		return &server.AdminError{Status: http.StatusServiceUnavailable, Msg: limited.Error()}
	}
	if mismatch, ok := errors.AsType[*golinkedin.AccountMismatchError](err); ok {
		return &server.AdminError{
			Status: http.StatusConflict,
			Msg:    fmt.Sprintf("the cookie belongs to linkedin member %q (%s), and account %q holds another member", mismatch.Got.Name(), mismatch.Got.ID, mismatch.Account),
		}
	}
	status := httpStatus(err)
	switch {
	case deadReason(err) == reasonExpired:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "linkedin rejected the cookie"}
	case deadReason(err) == reasonChallenge:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "linkedin asks for a verification: complete it in a browser and import the cookie again"}
	case status != 0:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: fmt.Sprintf("linkedin answered HTTP %d", status)}
	case ctx.Err() != nil:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "linkedin import: " + ctx.Err().Error()}
	default:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "linkedin unreachable or the member check failed"}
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
		since, err := s.status.DeadSince(ctx, name)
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

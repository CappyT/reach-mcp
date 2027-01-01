package twitter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	gotwitter "github.com/CappyT/go-twitter"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ImportAccount implements server.AccountAdmin. It stores the cookies of the
// Cookie header line under the label name after a check with them, and clears
// the dead mark. A stored label takes only cookies of the same user.
func (s *Sessions) ImportAccount(ctx context.Context, name, line string) (string, error) {
	if !config.ValidLabel(name) {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("account %q does not match [a-z0-9-]+", name)}
	}
	cookies, err := parseCookies(line)
	if err != nil {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: err.Error()}
	}
	// The cookies are secrets before X accepts them.
	s.addSecrets(slices.Collect(maps.Values(cookies))...)
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()
	err = s.throttle.Do(ctx, name, func(ctx context.Context) error {
		// Import checks and stores in one step, so the lock covers its requests.
		s.mu.Lock()
		defer s.mu.Unlock()
		sess, _, err := s.client.Import(ctx, name, cookies)
		if err != nil {
			return err
		}
		s.cache[name] = newCachedSession(sess)
		return nil
	})
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "x account import failed",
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
	if mismatch, ok := errors.AsType[*gotwitter.AccountMismatchError](err); ok {
		return &server.AdminError{
			Status: http.StatusConflict,
			Msg:    fmt.Sprintf("the cookies belong to x user %q (%s), and account %q holds user %s", mismatch.Got.Handle, mismatch.Got.ID, mismatch.Name, mismatch.Stored),
		}
	}
	reason := deadReason(err)
	status := failedStatus(err)
	switch {
	case reason == reasonExpired:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "x rejected the cookies"}
	case reason != "":
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "x refused the account: " + ownerSteps[reason]}
	case isOutdated(err):
		return &server.AdminError{Status: http.StatusBadGateway, Msg: outdatedMsg}
	case status != 0:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: fmt.Sprintf("x answered HTTP %d", status)}
	case ctx.Err() != nil:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "x import: " + ctx.Err().Error()}
	default:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "x unreachable or the user check failed"}
	}
}

// ListAccounts implements server.AccountAdmin.
func (s *Sessions) ListAccounts(ctx context.Context) ([]server.Account, error) {
	return s.status.Accounts(ctx, s.client.Accounts(), s.state.SaveFailedAt())
}

// parseCookies returns the cookies of a Cookie header line. It keeps all of
// them, so that the session looks like the browser. No error holds a value.
//
// http.ParseCookie refuses the JSON that some x.com cookies hold, and removes
// the quotes that are a part of personalization_id.
func parseCookies(line string) (map[string]string, error) {
	line = strings.TrimSpace(line)
	if name, rest, ok := strings.Cut(line, ":"); ok && strings.EqualFold(name, "cookie") {
		line = rest
	}
	if strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return nil, errors.New("the cookie line holds a control character")
	}
	cookies := make(map[string]string)
	for pair := range strings.SplitSeq(line, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(pair), "=")
		if name != "" && value != "" {
			cookies[name] = value
		}
	}
	for _, name := range []string{"auth_token", "ct0"} {
		if cookies[name] == "" {
			return nil, fmt.Errorf("the cookie line has no %s", name)
		}
	}
	return cookies, nil
}

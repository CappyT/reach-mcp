package youtube

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ImportAccount implements server.AccountAdmin. It stores the cookies of the
// Cookie header line under the label name after a check with them, and clears
// the dead mark. A stored label takes only cookies of the same channel.
func (s *Sessions) ImportAccount(ctx context.Context, name, line string) (string, error) {
	if name == config.AnonymousAccount {
		return "", &server.AdminError{Status: http.StatusMethodNotAllowed, Msg: fmt.Sprintf("the youtube account %q takes no cookie: import the cookies under another label", name)}
	}
	if !config.ValidLabel(name) {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("account %q does not match [a-z0-9-]+", name)}
	}
	cookies, err := parseCookies(line)
	if err != nil {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: err.Error()}
	}
	// The cookies are secrets before YouTube accepts them.
	s.addSecrets(slices.Collect(maps.Values(cookies))...)
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()
	err = s.throttle.Do(ctx, name, func(ctx context.Context) error {
		// Import checks and stores in one step, so the lock covers its requests.
		s.mu.Lock()
		defer s.mu.Unlock()
		sess, err := s.client.Import(ctx, name, cookies)
		if err != nil {
			return err
		}
		s.cache[name] = newCachedSession(sess)
		return nil
	})
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "youtube account import failed",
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
	if mismatch, ok := errors.AsType[*goyoutube.AccountMismatchError](err); ok {
		return &server.AdminError{
			Status: http.StatusConflict,
			Msg:    fmt.Sprintf("the cookies belong to youtube channel %q (%s), and account %q holds another channel", mismatch.Got.Title, mismatch.Got.ID, mismatch.Account),
		}
	}
	status := httpStatus(err)
	switch {
	case errors.Is(err, goyoutube.ErrNoActiveChannel):
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "these cookies have several youtube channels and none is active: select the channel on youtube.com and import the cookies again"}
	case deadReason(err) == reasonExpired:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "youtube rejected the cookies"}
	case deadReason(err) == reasonChallenge:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "youtube asks for a verification: complete it in a browser and import the cookies again"}
	case status != 0 && status != http.StatusOK:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: fmt.Sprintf("youtube answered HTTP %d", status)}
	case ctx.Err() != nil:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "youtube import: " + ctx.Err().Error()}
	default:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "youtube unreachable or the channel check failed"}
	}
}

// ListAccounts implements server.AccountAdmin. The anonymous Account comes
// first. It has no session that can die or fail to save.
func (s *Sessions) ListAccounts(ctx context.Context) ([]server.Account, error) {
	owned, err := s.status.Accounts(ctx, s.client.Accounts(), s.state.SaveFailedAt())
	if err != nil {
		return nil, err
	}
	return append([]server.Account{{Platform: platform, Name: config.AnonymousAccount}}, owned...), nil
}

// signingCookies are the cookies that can sign a request. One is enough.
var signingCookies = []string{"SAPISID", "__Secure-1PAPISID", "__Secure-3PAPISID"}

// parseCookies returns the cookies of a Cookie header line. It keeps all of
// them, because the smallest set that YouTube accepts is not known. No error
// holds a value.
func parseCookies(line string) (map[string]string, error) {
	line = strings.TrimSpace(line)
	if name, rest, ok := strings.Cut(line, ":"); ok && strings.EqualFold(name, "cookie") {
		line = rest
	}
	parsed, err := http.ParseCookie(strings.Trim(line, "; "))
	if err != nil {
		return nil, fmt.Errorf("the cookie line does not parse: %w", err)
	}
	cookies := make(map[string]string)
	for _, c := range parsed {
		if strings.Contains(c.Value, " ") {
			return nil, fmt.Errorf("the cookie %s holds a space", c.Name)
		}
		if c.Value != "" {
			cookies[c.Name] = c.Value
		}
	}
	if !slices.ContainsFunc(signingCookies, func(name string) bool { return cookies[name] != "" }) {
		return nil, fmt.Errorf("the cookie line has none of %s", strings.Join(signingCookies, ", "))
	}
	return cookies, nil
}

package instagram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/accounts"
	"github.com/CappyT/go-instagram/model"
	istore "github.com/CappyT/go-instagram/store"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ImportAccount implements server.AccountAdmin. It stores the cookies of the
// Cookie header line under the label name after one read with them, and clears
// the dead mark. A stored label takes only cookies of the same user.
func (s *Sessions) ImportAccount(ctx context.Context, name, line string) (string, error) {
	if !config.ValidLabel(name) {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: fmt.Sprintf("account %q does not match [a-z0-9-]+", name)}
	}
	cookies, err := parseCookies(line)
	if err != nil {
		return "", &server.AdminError{Status: http.StatusBadRequest, Msg: err.Error()}
	}
	// The cookies are secrets before Instagram accepts them.
	s.addSecrets(cookieSecrets(cookies)...)
	ctx, cancel := context.WithTimeout(ctx, s.deadline)
	defer cancel()

	sess, user, err := s.checkCookies(ctx, name, cookies)
	if err == nil {
		err = s.store(ctx, name, sess, user)
	}
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "instagram account import failed",
			slog.String("account", name), slog.String("error", err.Error()))
		return "", importError(ctx, err)
	}
	if err := s.status.Imported(ctx, name); err != nil {
		return "", err
	}
	return name, nil
}

// checkCookies reads the user behind cookies. It works on a client in memory,
// because goinstagram.Client.Import stores the cookies before it checks them.
func (s *Sessions) checkCookies(ctx context.Context, name string, cookies map[string]string) (*goinstagram.Session, *model.User, error) {
	client, err := s.newClient(&istore.MemoryStore{State: &istore.State{Version: 1, Identity: s.client.Identity()}})
	if err != nil {
		return nil, nil, err
	}
	sess, err := client.Import(ctx, name, cookies)
	if err != nil {
		return nil, nil, err
	}
	var user *model.User
	err = s.throttle.Do(ctx, name, func(ctx context.Context) (err error) {
		user, err = accounts.CurrentUser(ctx, sess.API())
		return withoutURL(err)
	})
	s.addSecrets(append(cookieSecrets(sess.Cookies()), sess.WwwClaim())...)
	if err == nil && user.UserID() == "" {
		err = errors.New("the answer names no user")
	}
	return sess, user, err
}

// mismatchError reports cookies of another user than the one of the label.
type mismatchError struct{ account, username, userID string }

func (e *mismatchError) Error() string {
	return fmt.Sprintf("the cookies belong to instagram user %q (%s), and account %q holds another user", e.username, e.userID, e.account)
}

// store saves the cookies of the checked sess under name and makes them the
// ones of the next call.
func (s *Sessions) store(ctx context.Context, name string, sess *goinstagram.Session, user *model.User) error {
	id := user.UserID().String()
	cookies := sess.Cookies()
	cookies["ds_user_id"] = id
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, err := s.client.Use(ctx, name); err == nil && old.UserID() != id {
		return &mismatchError{account: name, username: user.Username, userID: id}
	}
	stored, err := s.client.Import(ctx, name, cookies)
	if err != nil {
		return err
	}
	s.cache[name] = newCachedSession(stored)
	return nil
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
	if mismatch, ok := errors.AsType[*mismatchError](err); ok {
		return &server.AdminError{Status: http.StatusConflict, Msg: mismatch.Error()}
	}
	status := httpStatus(err)
	switch {
	case deadReason(err) == reasonExpired:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "instagram rejected the cookies"}
	case deadReason(err) == reasonChallenge:
		return &server.AdminError{Status: http.StatusUnprocessableEntity, Msg: "instagram asks for a verification: complete it in the app or in a browser and import the cookies again"}
	case status != 0:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: fmt.Sprintf("instagram answered HTTP %d", status)}
	case ctx.Err() != nil:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "instagram import: " + ctx.Err().Error()}
	default:
		return &server.AdminError{Status: http.StatusBadGateway, Msg: "instagram unreachable or the user check failed"}
	}
}

// ListAccounts implements server.AccountAdmin.
func (s *Sessions) ListAccounts(ctx context.Context) ([]server.Account, error) {
	return s.status.Accounts(ctx, slices.Sorted(slices.Values(s.client.Accounts())), s.state.SaveFailedAt())
}

// importedCookies are the cookies that an import keeps.
var importedCookies = []string{"sessionid", "csrftoken", "ds_user_id", "mid", "ig_did", "rur", "datr"}

// sessionUser matches the user id at the start of a sessionid.
var sessionUser = regexp.MustCompile(`^([0-9]+)(?:%3A|%3a|:)`)

// parseCookies returns the session cookies of a Cookie header line. No error
// holds a value.
func parseCookies(line string) (map[string]string, error) {
	line = strings.TrimSpace(line)
	if name, rest, ok := strings.Cut(line, ":"); ok && strings.EqualFold(name, "cookie") {
		line = rest
	}
	// Instagram writes the commas of rur as \054, and http.ParseCookie refuses
	// a backslash.
	parsed, err := http.ParseCookie(strings.ReplaceAll(strings.Trim(line, "; "), `\054`, ","))
	if err != nil {
		return nil, fmt.Errorf("the cookie line does not parse: %w", err)
	}
	cookies := make(map[string]string)
	for _, c := range parsed {
		if c.Value != "" && slices.Contains(importedCookies, c.Name) {
			cookies[c.Name] = c.Value
		}
	}
	for _, name := range []string{"sessionid", "csrftoken"} {
		if cookies[name] == "" {
			return nil, fmt.Errorf("the cookie line has no %s", name)
		}
	}
	if cookies["ds_user_id"] == "" {
		m := sessionUser.FindStringSubmatch(cookies["sessionid"])
		if m == nil {
			return nil, errors.New("the cookie line has no ds_user_id")
		}
		cookies["ds_user_id"] = m[1]
	}
	return cookies, nil
}

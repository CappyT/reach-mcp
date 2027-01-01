package twitter

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-twitter/api"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/store"
)

const rotatedCSRF = "rotatedcsrfvalue"

// rotated answers with a new ct0.
func rotated(r reply) reply {
	r.Header = http.Header{"Set-Cookie": {"ct0=" + rotatedCSRF + "; Domain=.x.com; Path=/; Secure"}}
	return r
}

func TestRate(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pPost, post(bobPost))
	read := func() { h.result(t, "x_get_post", map[string]any{"post": "200"}, new(postOut)) }
	for range maxBurst {
		read()
	}
	if h.clock.slept != 0 {
		t.Errorf("the burst waited %v", h.clock.slept)
	}
	read()
	if h.clock.slept != 2*time.Second {
		t.Errorf("the call after the burst waited %v, want 2s", h.clock.slept)
	}
}

func TestRateLimitHoldsTheAccount(t *testing.T) {
	reset := time.Date(2026, 12, 29, 10, 11, 0, 0, time.UTC)
	withReset := reply{Status: 429, Header: http.Header{
		"X-Rate-Limit-Limit": {"50"}, "X-Rate-Limit-Remaining": {"0"}, "X-Rate-Limit-Reset": {fmt.Sprint(reset.Unix())},
	}}
	for name, tc := range map[string]struct {
		answer reply
		want   string
	}{
		"reset time":         {withReset, "2026-12-29T10:11:00Z"},
		"no reset time":      {tooMany, "2026-12-29T11:04:00Z"},
		"refused as a robot": {automated, "2026-12-29T11:04:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			h.fake.On(pPost, tc.answer)
			args := map[string]any{"post": "200"}
			h.toolError(t, "x_get_post", args, "rate_limited: retry after "+tc.want)
			if n := h.sentBy(func() { h.toolError(t, "x_get_post", args, "rate_limited: retry after "+tc.want) }); n != 0 {
				t.Errorf("a held account sent %d requests", n)
			}
			if h.dead(t) {
				t.Error("a rate limit marked the account")
			}
		})
	}
}

func TestRefusedSessionStopsTheAccount(t *testing.T) {
	for name, tc := range map[string]struct {
		op           string
		answer       reply
		text, reason string
	}{
		"expired":         {pPost, loginRequired, "needs a new cookie import", reasonExpired},
		"locked":          {pPost, locked, "https://x.com/account/access and imports the cookies again", reasonLocked},
		"suspended":       {pPost, suspended, "appeals there, and imports the cookies again", reasonSuspended},
		"home page login": {twittertest.Home, reply{Body: `<a href="/account/access">`}, "https://x.com/account/access", reasonLocked},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			// A new Session has to sign again.
			if err := h.s.connect(); err != nil {
				t.Fatal(err)
			}
			h.fake.On(tc.op, tc.answer)
			args := map[string]any{"post": "200"}
			text, isErr := h.callTool(t, "x_get_post", args)
			if !isErr || !strings.HasPrefix(text, `needs_import: x account "brand"`) || !strings.Contains(text, tc.text) {
				t.Errorf("error = %q", text)
			}
			if !h.dead(t) || !strings.Contains(h.logs.String(), `"reason":"`+tc.reason+`"`) {
				t.Errorf("dead = %v, logs:\n%s", h.dead(t), h.logs)
			}
			if n := h.sentBy(func() { h.toolError(t, "x_get_post", args, "needs_import: ") }); n != 0 {
				t.Errorf("a dead account sent %d requests", n)
			}
		})
	}
}

func TestUnknownAccountNeedsAnImport(t *testing.T) {
	h := newHarness(t)
	h.toolError(t, "x_get_profile", nil, `needs_import: x account "brand" is not imported`)
}

func TestRotationIsSaved(t *testing.T) {
	for name, answer := range map[string]reply{"after a success": post(bobPost), "after an error": {Status: 500}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			h.fake.On(pPost, rotated(answer), post(bobPost))
			h.callTool(t, "x_get_post", map[string]any{"post": "200"})
			if got := h.storedCookies(t); got["ct0"] != rotatedCSRF || got["auth_token"] != testToken {
				t.Errorf("stored cookies = %v", got)
			}
			h.callTool(t, "x_get_post", map[string]any{"post": "200"})
			if !strings.Contains(h.last().Cookie, "ct0="+rotatedCSRF) {
				t.Error("the next call does not send the rotated cookie")
			}
		})
	}
}

func TestFailedRotationSaveKeepsTheResult(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	h.fake.On(pPost, rotated(post(bobPost)), post(bobPost))
	h.result(t, "x_get_post", map[string]any{"post": "200"}, new(postOut))
	if !strings.Contains(h.logs.String(), `"level":"ERROR","msg":"x session not saved","account":"brand"`) {
		t.Errorf("no error line:\n%s", h.logs)
	}
	h.exec(t, `DROP TRIGGER fail_save`)
	h.result(t, "x_get_post", map[string]any{"post": "200"}, new(postOut))
	if got := h.storedCookies(t)["ct0"]; got != rotatedCSRF {
		t.Errorf("the next call stored the cookie %q", got)
	}
}

// The answer of a call that began before an import arrives after it.
func TestCallBeforeAnImportDoesNotOverwriteTheNewCookies(t *testing.T) {
	for name, tc := range map[string]struct {
		answer reply
		want   string
	}{
		"rotation": {rotated(post(bobPost)), ""},
		"refusal":  {loginRequired, "upstream: x session replaced during the call; retry"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			tc.answer.Before = func() {
				if _, err := h.s.ImportAccount(t.Context(), testAccount, newLine); err != nil {
					t.Error(err)
				}
			}
			h.fake.On(pPost, tc.answer)
			args := map[string]any{"post": "200"}
			if tc.want == "" {
				h.result(t, "x_get_post", args, new(postOut))
			} else {
				h.toolError(t, "x_get_post", args, tc.want)
			}
			if got := h.storedCookies(t); got["auth_token"] != newToken || got["ct0"] != "newcsrfvalue" {
				t.Errorf("stored cookies = %v, want the imported ones", got)
			}
			if h.dead(t) {
				t.Error("the old session marked the new one")
			}
		})
	}
}

func TestSecretsReachTheRedactor(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pPost, rotated(post(bobPost)))
	h.result(t, "x_get_post", map[string]any{"post": "200"}, new(postOut))
	h.s.logger.Info(testToken + " " + testCSRF + " " + rotatedCSRF)
	for _, v := range []string{testToken, testCSRF, rotatedCSRF} {
		if strings.Contains(h.logs.String(), v) {
			t.Errorf("the logs hold %s", v)
		}
	}

	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secrets []string
	if _, err := NewSessions(db, config.DefaultLimits, h.s.logger, func(v ...string) { secrets = append(secrets, v...) }, h.clock); err != nil {
		t.Fatal(err)
	}
	slices.Sort(secrets)
	// A short value such as the one of lang would blank unrelated text.
	if want := []string{testToken, rotatedCSRF}; !slices.Equal(secrets, want) {
		t.Errorf("registered on load = %v, want %v", secrets, want)
	}
}

func TestReloadTakesOverTheCookiesOfAnotherProcess(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := NewSessions(db, config.DefaultLimits, h.s.logger, func(...string) {}, h.clock, h.fake.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportAccount(t.Context(), testAccount, newLine); err != nil {
		t.Fatal(err)
	}
	if err := h.s.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.fake.On(pPost, post(bobPost))
	h.result(t, "x_get_post", map[string]any{"post": "200"}, new(postOut))
	if !strings.Contains(h.last().Cookie, "auth_token="+newToken) {
		t.Error("the call sends the old cookies")
	}
}

func TestHoldEnd(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		err  error
		want time.Duration
	}{
		"reset":          {&api.Error{Reset: now.Add(5 * time.Minute)}, 5 * time.Minute},
		"reset long ago": {&api.Error{Reset: now.Add(-time.Minute)}, time.Hour},
		"no reset":       {&api.Error{}, time.Hour},
		"other error":    {errors.New("x"), time.Hour},
	} {
		if got := holdEnd(now, tc.err).Sub(now); got != tc.want {
			t.Errorf("%s: hold = %v, want %v", name, got, tc.want)
		}
	}
}

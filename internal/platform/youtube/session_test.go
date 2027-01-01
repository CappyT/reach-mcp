package youtube

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
)

const rotatedValue = "rotatedcookievalue"

// rotated answers with a new value of one cookie.
func rotated(r reply) reply {
	r.header = http.Header{"Set-Cookie": {"SIDCC=" + rotatedValue + "; Domain=.youtube.com; Path=/; Secure"}}
	return r
}

func TestRate(t *testing.T) {
	for name, tc := range map[string]struct {
		call  func(t *testing.T, h *harness)
		burst int
		wait  time.Duration
	}{
		"owner": {func(t *testing.T, h *harness) {
			h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
		}, 10, 2 * time.Second},
		"anonymous": {func(t *testing.T, h *harness) {
			h.result(t, searchTool, map[string]any{"query": "steam"}, new(searchOut))
		}, 20, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pHistory, list(videoItem))
			h.fake.on(pSearch, list(videoItem))
			for range tc.burst {
				tc.call(t, h)
			}
			if h.clock.slept != 0 {
				t.Errorf("the burst waited %v", h.clock.slept)
			}
			tc.call(t, h)
			if h.clock.slept != tc.wait {
				t.Errorf("the call after the burst waited %v, want %v", h.clock.slept, tc.wait)
			}
		})
	}
}

func TestRotationIsSaved(t *testing.T) {
	// YouTube rotates cookies on an answer that go-youtube cannot read too.
	for name, answer := range map[string]reply{"after a success": list(videoItem), "after an error": in(`"x":1`)} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pHistory, rotated(answer), list(videoItem))
			h.callTool(t, feedTool, map[string]any{"feed": feedHistory})
			if got := h.storedCookies(t); got["SIDCC"] != rotatedValue || got["SAPISID"] != testSID {
				t.Errorf("stored cookies = %v", got)
			}
			h.callTool(t, feedTool, map[string]any{"feed": feedHistory})
			if !strings.Contains(h.last().cookie, "SIDCC="+rotatedValue) {
				t.Error("the next call does not send the rotated cookie")
			}
		})
	}
}

func TestFailedRotationSaveKeepsTheResult(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	h.fake.on(pHistory, rotated(list(videoItem)), list(videoItem))
	h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
	if !strings.Contains(h.logs.String(), `"level":"ERROR","msg":"youtube session not saved","account":"brand"`) {
		t.Errorf("no error line:\n%s", h.logs)
	}
	h.exec(t, `DROP TRIGGER fail_save`)
	h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
	if got := h.storedCookies(t)["SIDCC"]; got != rotatedValue {
		t.Errorf("the next call stored the cookie %q", got)
	}
}

// The answer of a call that began before an import arrives after it.
func TestCallBeforeAnImportDoesNotOverwriteTheNewCookies(t *testing.T) {
	for name, tc := range map[string]struct {
		answer reply
		want   string
	}{
		"rotation": {rotated(list(videoItem)), ""},
		"refusal":  {signedOut, "upstream: youtube session replaced during the call; retry"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			tc.answer.before = func() {
				if _, err := h.s.ImportAccount(t.Context(), testAccount, newLine); err != nil {
					t.Error(err)
				}
			}
			h.fake.on(pHistory, tc.answer)
			if tc.want == "" {
				h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
			} else {
				h.toolError(t, feedTool, map[string]any{"feed": feedHistory}, tc.want)
			}
			if got := h.storedCookies(t); got["SAPISID"] != "newsapisidvalue" || got["SIDCC"] != "" {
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
	h.fake.on(pHistory, rotated(list(videoItem)))
	h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
	h.s.logger.Info(testSID + " " + rotatedValue)
	for _, v := range []string{testSID, rotatedValue} {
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
	// A short value such as the one of PREF would blank unrelated text.
	if want := []string{"fakelogininfo", testSID, "fakesidvalue", rotatedValue}; !slices.Equal(secrets, want) {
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
	other, err := NewSessions(db, config.DefaultLimits, h.s.logger, func(...string) {}, h.clock, goyoutube.WithHTTPClient(&http.Client{Transport: h.fake}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportAccount(t.Context(), testAccount, newLine); err != nil {
		t.Fatal(err)
	}
	if err := h.s.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.fake.on(pHistory, list(videoItem))
	h.result(t, feedTool, map[string]any{"feed": feedHistory}, new(videosOut))
	if !strings.Contains(h.last().cookie, "SAPISID=newsapisidvalue") {
		t.Error("the call sends the old cookies")
	}
}

func TestHoldEnd(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		err  error
		want time.Duration
	}{
		"Retry-After":    {&goyoutube.Error{Err: goyoutube.ErrRateLimited, RetryAfter: 2 * time.Minute}, 2 * time.Minute},
		"no Retry-After": {&goyoutube.Error{Err: goyoutube.ErrRateLimited}, time.Hour},
		"other error":    {errors.New("x"), time.Hour},
	} {
		if got := holdEnd(ownerHold)(now, tc.err).Sub(now); got != tc.want {
			t.Errorf("%s: hold = %v, want %v", name, got, tc.want)
		}
	}
}

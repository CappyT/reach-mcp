package instagram

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	goinstagram "github.com/CappyT/go-instagram"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
)

// rotated answers with new values of two cookies and of the www claim.
func rotated(r reply) reply {
	r.header = http.Header{
		"Set-Cookie":         {"csrftoken=rotatedcsrfvalue; Path=/; Secure"},
		"Ig-Set-Ig-U-Rur":    {"FAK,9001,1790000000:01f7rotated"},
		"X-Ig-Set-Www-Claim": {"hmac.fakerotatedclaim"},
	}
	return r
}

func TestHoldLastsOneHour(t *testing.T) {
	for name, refusal := range map[string]reply{"429": tooMany, "action block": actionBlock} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.on(pMe, refusal, fixture(t, "current_user.json"))
			until := h.clock.Now().Add(time.Hour)
			wantHeld := func() {
				t.Helper()
				_, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
				if want := (&throttle.RateLimitedError{RetryAt: until}).Error(); err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
			}
			wantHeld()
			h.clock.Advance(time.Hour - time.Second)
			wantHeld()
			if n := len(h.fake.sent()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
			h.clock.Advance(time.Second)
			if _, err := h.s.ImportAccount(t.Context(), testAccount, testLine); err != nil {
				t.Errorf("after the hold: %v", err)
			}
		})
	}
}

func TestRate(t *testing.T) {
	low := config.DefaultLimits
	low.RatePerMinute, low.Burst = 6, 2
	for name, tc := range map[string]struct {
		limits config.Limits
		burst  int
		wait   time.Duration
	}{
		"default limits":     {config.DefaultLimits, 10, 2 * time.Second},
		"lower config limit": {low, 2, 10 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, tc.limits)
			for range tc.burst {
				if _, err := h.s.ImportAccount(t.Context(), testAccount, testLine); err != nil {
					t.Fatal(err)
				}
			}
			if h.clock.slept != 0 {
				t.Errorf("the burst waited %v", h.clock.slept)
			}
			if _, err := h.s.ImportAccount(t.Context(), testAccount, testLine); err != nil {
				t.Fatal(err)
			}
			if h.clock.slept != tc.wait {
				t.Errorf("the call after the burst waited %v, want %v", h.clock.slept, tc.wait)
			}
		})
	}
}

func TestRotationIsSaved(t *testing.T) {
	for name, answer := range map[string]reply{"after a success": fixture(t, "post.json"), "after an error": notFound} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pPost, rotated(answer), fixture(t, "post.json"))
			h.callTool(t, "instagram_get_post", map[string]any{"post": "1000"})
			st, err := h.s.state.Load(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			acct := st.Accounts[testAccount]
			if acct.Cookies["csrftoken"] != "rotatedcsrfvalue" || acct.Cookies["rur"] != "FAK,9001,1790000000:01f7rotated" ||
				acct.Cookies["sessionid"] != testSession || acct.WwwClaim != "hmac.fakerotatedclaim" {
				t.Errorf("stored account = %+v", acct)
			}
			h.callTool(t, "instagram_get_post", map[string]any{"post": "1000"})
			sent := h.fake.sent()
			if !strings.Contains(sent[len(sent)-1].cookie, "csrftoken=rotatedcsrfvalue") {
				t.Error("the next call does not send the rotated cookie")
			}
		})
	}
}

func TestFailedRotationSaveKeepsTheResult(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	h.fake.on(pPost, rotated(fixture(t, "post.json")), fixture(t, "post.json"))
	h.result(t, "instagram_get_post", map[string]any{"post": "1000"}, new(postOut))
	if !strings.Contains(h.logs.String(), `"level":"ERROR","msg":"instagram session not saved","account":"brand"`) {
		t.Errorf("no error line:\n%s", h.logs)
	}
	h.exec(t, `DROP TRIGGER fail_save`)
	h.result(t, "instagram_get_post", map[string]any{"post": "1000"}, new(postOut))
	if got := h.storedCookies(t)["csrftoken"]; got != "rotatedcsrfvalue" {
		t.Errorf("the next call stored the csrftoken %q", got)
	}
}

// The answer of a call that began before an import arrives after it.
func TestCallBeforeAnImportDoesNotOverwriteTheNewCookies(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	started, release := make(chan struct{}), make(chan struct{})
	answer := rotated(fixture(t, "post.json"))
	answer.before = func() {
		close(started)
		<-release
	}
	h.fake.on(pPost, answer)
	c := &call{a: h.a, account: testAccount}
	done := make(chan error, 1)
	go func() {
		_, err := c.post(t.Context(), "1000")
		done <- err
	}()
	<-started
	if _, err := h.s.ImportAccount(t.Context(), testAccount, newLine); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := h.storedCookies(t)
	if got["sessionid"] != "9001%3Anewsessionvalue%3A7" || got["csrftoken"] != "newcsrftokenvalue" {
		t.Errorf("stored cookies = %v, want the imported ones", got)
	}
}

func TestSecretsReachTheRedactor(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, rotated(fixture(t, "post.json")))
	h.callTool(t, "instagram_get_post", map[string]any{"post": "1000"})
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secrets []string
	s, err := NewSessions(db, config.DefaultLimits, h.s.logger, func(v ...string) { secrets = append(secrets, v...) }, h.clock,
		goinstagram.WithHTTPClient(&http.Client{Transport: h.fake}))
	if err != nil {
		t.Fatal(err)
	}
	id := s.client.Identity()
	for name, v := range map[string]string{
		"sessionid": testSession, "csrftoken": "rotatedcsrfvalue", "mid": "fakemidvalue", "rur": "FAK,9001,1790000000:01f7rotated",
		"www claim": "hmac.fakerotatedclaim", "device id": id.DeviceID, "android id": id.AndroidID, "phone id": id.PhoneID,
	} {
		if v == "" || !slices.Contains(secrets, v) {
			t.Errorf("the %s is not registered on load", name)
		}
	}
	// A short value would blank unrelated text in every log line.
	s.addSecrets("0", "FAK")
	if slices.Contains(secrets, ownID) || slices.Contains(secrets, "0") || slices.Contains(secrets, "FAK") {
		t.Error("the user id or a short value is registered")
	}
}

func TestDeadlineDoesNotStopTheRotationSave(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	ctx, cancel := context.WithCancel(t.Context())
	answer := rotated(fixture(t, "post.json"))
	h.fake.on(pPost, answer)
	c := &call{a: h.a, account: testAccount}
	err := c.do(ctx, "media.ByCode", func(ctx context.Context, sess *goinstagram.Session) error {
		_, err := sess.Media().ByCode(ctx, "1000")
		cancel()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.storedCookies(t)["csrftoken"]; got != "rotatedcsrfvalue" {
		t.Errorf("stored csrftoken = %q", got)
	}
}

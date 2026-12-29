package linkedin

import (
	"net/http"
	"slices"
	"testing"
	"time"

	golinkedin "github.com/CappyT/go-linkedin"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/throttle"
)

func TestHoldAfterARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		refusal reply
		hold    time.Duration
	}{
		"999 without Retry-After": {denied, time.Hour},
		"429 with Retry-After":    {tooMany, 120 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.on(qMe, tc.refusal, fixture(t, "me.json"))
			until := h.clock.Now().Add(tc.hold)
			wantHeld := func() {
				t.Helper()
				_, err := h.s.ImportAccount(t.Context(), testAccount, testCookie)
				if want := (&throttle.RateLimitedError{RetryAt: until}).Error(); err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
			}
			wantHeld()
			h.clock.Advance(tc.hold - time.Second)
			wantHeld()
			if n := len(h.fake.sent()); n != 1 {
				t.Errorf("requests = %d, want 1", n)
			}
			h.clock.Advance(time.Second)
			if _, err := h.s.ImportAccount(t.Context(), testAccount, testCookie); err != nil {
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
		"default limits":     {config.DefaultLimits, 20, 2 * time.Second},
		"lower config limit": {low, 2, 10 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, tc.limits)
			for range tc.burst {
				if _, err := h.s.ImportAccount(t.Context(), testAccount, testCookie); err != nil {
					t.Fatal(err)
				}
			}
			if h.clock.slept != 0 {
				t.Errorf("the burst waited %v", h.clock.slept)
			}
			if _, err := h.s.ImportAccount(t.Context(), testAccount, testCookie); err != nil {
				t.Fatal(err)
			}
			if h.clock.slept != tc.wait {
				t.Errorf("the call after the burst waited %v, want %v", h.clock.slept, tc.wait)
			}
		})
	}
}

func TestSecretsOfTheStateReachTheRedactor(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secrets []string
	if _, err := NewSessions(db, config.DefaultLimits, h.s.logger, func(v ...string) { secrets = append(secrets, v...) }, h.clock,
		golinkedin.WithHTTPClient(&http.Client{Transport: h.fake})); err != nil {
		t.Fatal(err)
	}
	acct := st.Accounts[testAccount]
	for name, v := range map[string]string{"li_at": acct.Liat, "JSESSIONID": acct.CSRF, "device id": st.Identity.UDID} {
		if v == "" || !slices.Contains(secrets, v) {
			t.Errorf("the %s is not registered on load", name)
		}
	}
}

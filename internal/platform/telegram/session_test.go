package telegram

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/CappyT/go-telegram/telegramtest"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// openSame opens the database of a harness a second time.
func openSame(ctx context.Context, path string) (*store.DB, error) { return store.Open(ctx, path) }

func (h *harness) connected(t *testing.T) bool {
	t.Helper()
	sess, err := h.s.client.Use(t.Context(), testAccount)
	return err == nil && sess.Connected()
}

func TestAnUnknownAccountNeedsALogin(t *testing.T) {
	h := newHarness(t)
	wantError(t, h.me(t), `needs_import: telegram account "main" is not logged in: the Owner runs "reach-mcp account login telegram"`)
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Errorf("sent %v", calls)
	}
}

func TestReleaseEndsTheConnection(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	if !h.connected(t) {
		t.Fatal("no connection after a call: the test proves nothing")
	}
	h.s.Release()
	if h.connected(t) {
		t.Error("a connection is open after Release")
	}
	if err := h.me(t); err != nil || !h.connected(t) {
		t.Errorf("the next call = %v, connected = %v", err, h.connected(t))
	}
	h.s.Close()
	if h.connected(t) {
		t.Error("a connection is open after Close")
	}
}

// Two processes on one folder take turns as local.guard makes them. Each request
// checks that the other one holds no connection.
func TestTwoProcessesNeverHoldTwoConnections(t *testing.T) {
	first := newHarness(t)
	first.imported(t)
	first.s.Close()
	second := &harness{fake: &fakeTelegram{Server: first.fake.Server}, clock: first.clock, path: first.path, logs: first.logs}
	locks := map[*harness]*store.DB{first: first.start(t, store.OpenShared), second: second.start(t, store.OpenShared)}
	overlaps := 0
	check := func(other *harness) func() {
		return func() {
			if other.connected(t) {
				overlaps++
			}
		}
	}
	first.fake.before, second.fake.before = check(second), check(first)

	var wg sync.WaitGroup
	for h, db := range locks {
		wg.Go(func() {
			for range 5 {
				if err := db.Exclusive(t.Context(), platform, func() error {
					defer h.s.Release()
					if err := h.s.Reload(t.Context()); err != nil {
						return err
					}
					return h.me(t)
				}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if overlaps != 0 {
		t.Errorf("%d requests ran while the other process was connected", overlaps)
	}
}

func TestReloadTakesAnImportOfAnotherProcess(t *testing.T) {
	first := newHarness(t)
	first.imported(t)
	second := &harness{fake: &fakeTelegram{Server: first.fake.Server}, clock: first.clock, path: first.path, logs: first.logs}
	second.start(t, store.OpenShared)
	first.fake.Fail("users.getFullUser", 401, "AUTH_KEY_DUPLICATED")
	wantError(t, first.me(t), "needs_import: ")
	first.fake.Fail("users.getFullUser", 0, "")
	if _, err := second.s.ImportAccount(t.Context(), testAccount, exported(t)); err != nil {
		t.Fatal(err)
	}
	if err := first.s.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := first.me(t); err != nil {
		t.Errorf("after the import of the other process: %v", err)
	}
}

// An import ends the connection of the Account, so it waits for the calls in
// progress, and a call that starts next to it uses the new session.
func TestAnImportRunsAlone(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	line := exported(t)
	var wg sync.WaitGroup
	running, overlaps := 0, 0
	var mu sync.Mutex
	h.fake.before = func() {
		mu.Lock()
		running++
		if running > 1 {
			overlaps++
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
	}
	for range 3 {
		wg.Go(func() {
			if _, err := h.s.ImportAccount(t.Context(), testAccount, line); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Go(func() {
		for range 3 {
			if err := h.me(t); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Wait()
	if overlaps != 0 {
		t.Errorf("%d requests ran next to another one", overlaps)
	}
}

// A call that waits for an import ends at its deadline and says that it sent
// nothing, and an import that waits for a call does the same.
func TestAWaitForAnImportEndsAtTheDeadline(t *testing.T) {
	h, _ := toolHarness(t)
	h.a.limits.CallDeadline = 100 * time.Millisecond
	s := servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
	const waited = "the import of an account did not end before the call deadline: nothing was sent"
	within := func(name string, fn func()) {
		t.Helper()
		start := time.Now()
		fn()
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s ended after %s", name, d)
		}
	}

	var end func()
	lock := func() {
		var err error
		if end, err = h.s.using.alone(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	args := map[string]any{"chat": friend, "message_id": 101, "text": "x"}
	s.OnAsk = lock
	within("a write", func() {
		if text := s.Failed(t, "telegram_edit_message", args, tools.CodeUpstream); !strings.Contains(text, waited) {
			t.Errorf("error = %q", text)
		}
	})
	within("a read", func() {
		if text := s.Refused(t, messagesTool, map[string]any{"chat": friend}, tools.CodeUpstream); !strings.Contains(text, waited) {
			t.Errorf("error = %q", text)
		}
	})
	end()

	done, err := h.s.using.call(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.s.deadline = 100 * time.Millisecond
	within("an import", func() {
		_, err := h.s.ImportAccount(t.Context(), testAccount, exported(t))
		wantStatus(t, err, http.StatusServiceUnavailable)
	})
	done()

	// The import that gave up left the lock free.
	if err := h.me(t); err != nil {
		t.Error(err)
	}
	lock()
	end()
}

func TestAFloodWaitHoldsTheAccountForItsTime(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.Fail("users.getFullUser", 420, "FLOOD_WAIT_300")
	now := h.clock.Now()
	wantError(t, h.me(t), "rate_limited: retry after "+now.Add(5*time.Minute).Format(time.RFC3339))
	h.fake.Fail("users.getFullUser", 0, "")
	if calls := h.fake.sentBy(func() { wantError(t, h.me(t), "rate_limited: ") }); len(calls) != 0 {
		t.Errorf("sent %v during the pause", calls)
	}

	h.start(t, openSame)
	if calls := h.fake.sentBy(func() { wantError(t, h.me(t), "rate_limited: ") }); len(calls) != 0 {
		t.Errorf("sent %v during the pause, after a restart", calls)
	}
}

func TestSlowModeConcernsItsChatOnly(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.Fail("messages.sendMessage", 420, "SLOWMODE_WAIT_30")
	wantError(t, h.run(t, "SendText", func(ctx context.Context, sess *gotelegram.Session) error {
		_, err := sess.SendText(ctx, telegramtest.ForumID, "Hello", gotelegram.SendOptions{})
		return err
	}), "rate_limited: this chat has slow mode: it takes the next message in 30s")
	if err := h.me(t); err != nil {
		t.Errorf("the next call = %v", err)
	}
}

func TestTheRateIsCappedAt30PerMinute(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	start := h.clock.Now()
	for range maxBurst + 2 {
		if err := h.me(t); err != nil {
			t.Fatal(err)
		}
	}
	if waited := h.clock.Now().Sub(start); waited != 4*time.Second {
		t.Errorf("two calls after the burst waited %s, want 4s", waited)
	}
}

func TestARefusalOfThePaceSaysWhenToTryAgain(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	refusal := func(context.Context, *gotelegram.Session) error {
		return &gotelegram.PaceError{Wait: 11500 * time.Millisecond}
	}
	const want = `rate_limited: account "main" used up its requests: try again in 12s`
	wantError(t, h.run(t, "Me", refusal), want)
	wantError(t, h.a.mapWriteError(t.Context(), testAccount, &callError{"SendText", refusal(nil, nil)}), want)
	// It is no pause of Telegram, which would hold the Account.
	if err := h.me(t); err != nil {
		t.Errorf("the next call = %v", err)
	}
}

func TestErrorTable(t *testing.T) {
	for name, tc := range map[string]struct {
		code    int
		message string
		want    string
		dead    bool
	}{
		"revoked":         {401, "SESSION_REVOKED", `needs_import: telegram account "main" needs a new login: the Owner runs "reach-mcp account login telegram"`, true},
		"two connections": {406, "AUTH_KEY_DUPLICATED", "needs_import: ", true},
		"frozen":          {400, "FROZEN_METHOD_INVALID", `unavailable: telegram limited account "main" (FROZEN_METHOD_INVALID)`, false},
		"spam limit":      {400, "PEER_FLOOD", `unavailable: telegram limited account "main" (PEER_FLOOD)`, false},
		"not found":       {400, "CHANNEL_INVALID", "not_found: telegram has nothing under this reference", false},
		"no permission":   {400, "CHAT_ADMIN_REQUIRED", `unavailable: telegram does not permit this for account "main" (CHAT_ADMIN_REQUIRED)`, false},
		"other refusal":   {400, "FAKE_ERROR", "upstream: telegram refused the request (FAKE_ERROR)", false},
		"server error":    {500, "FAKE_ERROR", "upstream: telegram refused the request (FAKE_ERROR)", false},
		"no answer":       {0, "", "upstream: telegram call failed", false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			if tc.code == 0 {
				h.fake.Drop("users.getFullUser")
			} else {
				h.fake.Fail("users.getFullUser", tc.code, tc.message)
			}
			wantError(t, h.me(t), tc.want)
			if h.dead(t) != tc.dead {
				t.Errorf("dead = %v, want %v", h.dead(t), tc.dead)
			}
		})
	}
}

func TestAccessHashesStayOutOfTheLogs(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	st, err := h.s.state.Load(t.Context())
	if err != nil || len(st.Accounts[testAccount].Peers) == 0 {
		t.Fatalf("no stored chat: %v", err)
	}
	// The hashes of the fake Telegram are too short for the redactor.
	a := st.Accounts[testAccount]
	p := a.Peers[telegramtest.FriendID]
	p.Hash = -8123456789012345678
	a.Peers[telegramtest.FriendID] = p
	if err := (&secretStore{Store: h.s.state, secret: h.s.addSecrets}).Save(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	h.s.logger.Info("echo", "hash", "-8123456789012345678")
	if strings.Contains(h.logs.String(), "8123456789012345678") {
		t.Error("the logs hold an access hash")
	}
}

package telegram

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/CappyT/go-telegram/telegramtest"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	ae, ok := errors.AsType[*server.AdminError](err)
	if !ok || ae.Status != status {
		t.Fatalf("err = %v, want an AdminError with status %d", err, status)
	}
}

// storedKey returns the key of testAccount and its user id, as the next process
// loads them.
func (h *harness) storedKey(t *testing.T) (string, int64) {
	t.Helper()
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a := st.Accounts[testAccount]
	if a == nil {
		return "", 0
	}
	return a.Secrets()[0], a.UserID
}

func (h *harness) markDead(t *testing.T) {
	t.Helper()
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), "session_expired")
}

func TestImportAccountStoresTheSession(t *testing.T) {
	h := newHarness(t)
	line := exported(t)
	got, err := h.s.ImportAccount(t.Context(), testAccount, line+"\n")
	if err != nil || got != testAccount {
		t.Fatalf("ImportAccount = %q, %v", got, err)
	}
	if calls := h.fake.Calls(); len(calls) != 1 || calls[0] != "users.getFullUser" {
		t.Errorf("requests = %v, want one read of the user", calls)
	}
	key, user := h.storedKey(t)
	if key == "" || user != telegramtest.SelfID {
		t.Errorf("stored user = %d, key stored = %v", user, key != "")
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 1 || accounts[0] != (server.Account{Platform: platform, Name: testAccount}) {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
	h.s.logger.Info("echo", "line", line, "key", key)
	if logs := h.logs.String(); strings.Contains(logs, line) || strings.Contains(logs, key) {
		t.Errorf("the logs hold the session:\n%s", logs)
	}
}

func TestImportAccountRefusesABadRequest(t *testing.T) {
	line := exported(t)
	for name, tc := range map[string]struct{ account, line, text string }{
		"label":       {"Olga Example", line, "[a-z0-9-]+"},
		"a cookie":    {testAccount, "sessionid=fake", "not a session line"},
		"a part lost": {testAccount, line[:len(line)-20], "not a session line"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.s.ImportAccount(t.Context(), tc.account, tc.line)
			wantStatus(t, err, http.StatusBadRequest)
			if !strings.Contains(err.Error(), tc.text) || strings.Contains(err.Error(), tc.line) {
				t.Errorf("message = %q", err)
			}
			if calls := h.fake.Calls(); len(calls) != 0 {
				t.Errorf("sent %v", calls)
			}
		})
	}
}

// Each failed import keeps the stored session and the dead mark.
func TestImportAccountErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		code    int
		message string
		status  int
		text    string
	}{
		"revoked session":  {401, "AUTH_KEY_UNREGISTERED", http.StatusUnprocessableEntity, "log in again"},
		"two connections":  {406, "AUTH_KEY_DUPLICATED", http.StatusUnprocessableEntity, "log in again"},
		"flood wait":       {420, "FLOOD_WAIT_90", http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T10:05:30Z"},
		"refusal":          {400, "FAKE_ERROR", http.StatusBadGateway, "telegram answered FAKE_ERROR"},
		"a lost answer":    {0, "", http.StatusBadGateway, "user check failed"},
		"internal refusal": {500, "FAKE_ERROR", http.StatusBadGateway, "telegram answered FAKE_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.markDead(t)
			if tc.code == 0 {
				h.fake.Drop("users.getFullUser")
			} else {
				h.fake.Fail("users.getFullUser", tc.code, tc.message)
			}
			before, _ := h.storedKey(t)
			_, err := h.s.ImportAccount(t.Context(), testAccount, exported(t))
			wantStatus(t, err, tc.status)
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("message = %q, want %q in it", err, tc.text)
			}
			if after, _ := h.storedKey(t); after != before || !h.dead(t) {
				t.Errorf("a failed import changed the Account: key kept = %v, dead = %v", after == before, h.dead(t))
			}
		})
	}
}

func TestImportAccountOfAnotherUser(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.exec(t, `UPDATE platform_state SET state = replace(state, '"user_id":1001', '"user_id":1002')`)
	h.start(t, openSame)
	_, err := h.s.ImportAccount(t.Context(), testAccount, exported(t))
	wantStatus(t, err, http.StatusConflict)
	if !strings.Contains(err.Error(), "telegram user 1001") {
		t.Errorf("message = %q", err)
	}
}

func TestImportAccountThatIsNotSaved(t *testing.T) {
	h := newHarness(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE INSERT ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	_, err := h.s.ImportAccount(t.Context(), testAccount, exported(t))
	if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
		t.Fatalf("err = %v, want internal", err)
	}
	if accounts, err := h.s.ListAccounts(t.Context()); err != nil || len(accounts) != 0 {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
}

func TestImportAccountRevivesADeadAccount(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.Fail("users.getFullUser", 401, "SESSION_REVOKED")
	wantError(t, h.me(t), `needs_import: telegram account "main" needs a new login`)
	if !h.dead(t) {
		t.Fatal("the Account is not marked")
	}
	h.fake.Fail("users.getFullUser", 0, "")
	if calls := h.fake.sentBy(func() { wantError(t, h.me(t), "needs_import: ") }); len(calls) != 0 {
		t.Errorf("a dead Account sent %v", calls)
	}
	if _, err := h.s.ImportAccount(t.Context(), testAccount, exported(t)); err != nil {
		t.Fatal(err)
	}
	if err := h.me(t); err != nil || h.dead(t) {
		t.Errorf("after the import: %v, dead = %v", err, h.dead(t))
	}
}

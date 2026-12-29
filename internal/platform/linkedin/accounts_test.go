package linkedin

import (
	"errors"
	"net/http"
	"strings"
	"testing"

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

func (h *harness) storedCookie(t *testing.T) string {
	t.Helper()
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st.Accounts[testAccount].Liat
}

func TestImportAccountStoresTheCookieValue(t *testing.T) {
	for name, cookie := range map[string]string{
		"value":           testCookie,
		"with the prefix": "li_at=" + testCookie,
		"with attributes": " li_at=" + testCookie + "; Path=/; Secure",
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			got, err := h.s.ImportAccount(t.Context(), testAccount, cookie)
			if err != nil || got != testAccount {
				t.Fatalf("ImportAccount = %q, %v", got, err)
			}
			if stored := h.storedCookie(t); stored != testCookie {
				t.Errorf("stored cookie = %q", stored)
			}
			if sent := h.fake.sent(); len(sent) != 1 || !strings.HasPrefix(sent[0].cookie, "li_at="+testCookie+"; ") {
				t.Errorf("requests = %+v", sent)
			}
			accounts, err := h.s.ListAccounts(t.Context())
			if err != nil || len(accounts) != 1 || accounts[0].Platform != "linkedin" || accounts[0].Name != testAccount {
				t.Errorf("ListAccounts = %+v, %v", accounts, err)
			}
		})
	}
}

func TestImportAccountRefusesALabel(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.ImportAccount(t.Context(), "Jane Doe T", testCookie)
	wantStatus(t, err, http.StatusBadRequest)
	if !strings.Contains(err.Error(), "[a-z0-9-]+") {
		t.Errorf("message %q does not name the rule", err)
	}
	if n := len(h.fake.sent()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

// Each failed import keeps the stored session and the dead mark.
func TestImportAccountErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(t *testing.T) reply
		status int
		text   string
	}{
		"another member": {
			func(t *testing.T) reply { return fixture(t, "me.json", ownID, "ACoAAOTHER") },
			http.StatusConflict, `(ACoAAOTHER), and account "main"`,
		},
		"rejected cookie": {func(*testing.T) reply { return expired }, http.StatusUnprocessableEntity, "rejected the cookie"},
		"challenge":       {func(*testing.T) reply { return challenge }, http.StatusUnprocessableEntity, "verification"},
		"refusal":         {func(*testing.T) reply { return denied }, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"server error":    {func(*testing.T) reply { return serverError }, http.StatusBadGateway, "HTTP 503"},
		"unknown answer":  {func(*testing.T) reply { return reply{status: 200, body: "<html>"} }, http.StatusBadGateway, "member check failed"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
			h.fake.on(qMe, tc.answer(t))

			_, err := h.s.ImportAccount(t.Context(), testAccount, "new-cookie")
			wantStatus(t, err, tc.status)
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("message = %q, want %q in it", err, tc.text)
			}
			if got := h.storedCookie(t); got != testCookie {
				t.Errorf("a failed import stored %q", got)
			}
			if !h.dead(t) {
				t.Error("a failed import cleared the dead mark")
			}
		})
	}
}

func TestImportAccountStorageErrors(t *testing.T) {
	t.Run("state not saved", func(t *testing.T) {
		h := newHarness(t)
		h.imported(t)
		h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
		h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		_, err := h.s.ImportAccount(t.Context(), testAccount, "new-cookie")
		if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
			t.Fatalf("err = %v, want internal", err)
		}
		if !h.dead(t) || h.storedCookie(t) != testCookie {
			t.Error("a failed save changed the Account")
		}
		accounts, err := h.s.ListAccounts(t.Context())
		if err != nil || len(accounts) != 1 || accounts[0].SaveFailedAt == nil || accounts[0].DeadSince == nil {
			t.Errorf("ListAccounts = %+v, %v", accounts, err)
		}
	})
	t.Run("mark not cleared", func(t *testing.T) {
		h := newHarness(t)
		h.imported(t)
		h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
		h.exec(t, `CREATE TRIGGER fail_clear BEFORE DELETE ON accounts BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		_, err := h.s.ImportAccount(t.Context(), testAccount, testCookie)
		if _, ok := errors.AsType[*server.AdminError](err); err == nil || ok {
			t.Errorf("err = %v, want an error that answers 500", err)
		}
	})
}

func TestImportAccountDuringAHoldSendsNothing(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qMe, denied, fixture(t, "me.json"))
	_, err := h.s.ImportAccount(t.Context(), testAccount, testCookie)
	wantStatus(t, err, http.StatusServiceUnavailable)
	if n := h.sentBy(func() { _, err = h.s.ImportAccount(t.Context(), testAccount, testCookie) }); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	wantStatus(t, err, http.StatusServiceUnavailable)
}

func TestImportAccountClearsTheDeadMark(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
	if _, err := h.s.ImportAccount(t.Context(), testAccount, testCookie); err != nil {
		t.Fatal(err)
	}
	if h.dead(t) {
		t.Error("the mark stays after a good import")
	}
}

func TestFailedImportLogsNoCookie(t *testing.T) {
	h := newHarness(t)
	h.fake.on(qMe, reply{status: 500, body: "echo " + testCookie})
	if _, err := h.s.ImportAccount(t.Context(), testAccount, "li_at="+testCookie); err == nil || strings.Contains(err.Error(), testCookie) {
		t.Errorf("err = %v", err)
	}
	if logs := h.logs.String(); !strings.Contains(logs, "linkedin account import failed") || strings.Contains(logs, testCookie) {
		t.Errorf("logs = %s", logs)
	}
}

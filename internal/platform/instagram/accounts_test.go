package instagram

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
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

func (h *harness) storedCookies(t *testing.T) map[string]string {
	t.Helper()
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Accounts[testAccount] == nil {
		return nil
	}
	return st.Accounts[testAccount].Cookies
}

func (h *harness) markDead(t *testing.T) {
	t.Helper()
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
}

func TestParseCookies(t *testing.T) {
	base := map[string]string{"sessionid": testSession, "csrftoken": testCSRF, "ds_user_id": ownID}
	with := func(name, value string) map[string]string {
		out := maps.Clone(base)
		out[name] = value
		return out
	}
	const session = "sessionid=" + testSession + "; csrftoken=" + testCSRF
	for name, tc := range map[string]struct {
		line string
		want map[string]string
	}{
		"header with the prefix":         {"Cookie: " + session + "; ds_user_id=9001;\n", base},
		"user id from the session":       {session, base},
		"user id from an unescaped one":  {"sessionid=9001:fake; csrftoken=" + testCSRF, map[string]string{"sessionid": "9001:fake", "csrftoken": testCSRF, "ds_user_id": ownID}},
		"other cookies are dropped":      {session + "; wd=1x1; dpr=2; mid=fakemidvalue", with("mid", "fakemidvalue")},
		"quoted rur with octal escapes":  {session + `; rur="FAK\0549001\0541790000000:01f7fake"`, with("rur", "FAK,9001,1790000000:01f7fake")},
		"quoted rur with plain commas":   {session + `; rur="FAK,9001,1790000000:01f7fake"`, with("rur", "FAK,9001,1790000000:01f7fake")},
		"an empty cookie does not count": {session + "; mid=", base},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseCookies(tc.line)
			if err != nil || !maps.Equal(got, tc.want) {
				t.Errorf("parseCookies = %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestImportAccountStoresTheCookies(t *testing.T) {
	h := newHarness(t)
	me := fixture(t, "current_user.json")
	me.header = http.Header{"Ig-Set-Ig-U-Rur": {"FAK,9001,1790000000:01f7fake"}}
	h.fake.on(pMe, me)
	got, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
	if err != nil || got != testAccount {
		t.Fatalf("ImportAccount = %q, %v", got, err)
	}
	want := map[string]string{
		"sessionid": testSession, "csrftoken": testCSRF, "ds_user_id": ownID, "mid": "fakemidvalue",
		"rur": "FAK,9001,1790000000:01f7fake",
	}
	if stored := h.storedCookies(t); !maps.Equal(stored, want) {
		t.Errorf("stored cookies = %v, want %v", stored, want)
	}
	if sent := h.fake.sent(); len(sent) != 1 || sent[0].op != pMe || !strings.Contains(sent[0].cookie, "sessionid="+testSession) {
		t.Errorf("requests = %+v", sent)
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 1 || accounts[0].Platform != platform || accounts[0].Name != testAccount {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
}

func TestListAccountsIsSorted(t *testing.T) {
	h := newHarness(t)
	names := []string{"a", "b", "c", "d", "e"}
	for i := range names {
		if _, err := h.s.ImportAccount(t.Context(), names[len(names)-1-i], testLine); err != nil {
			t.Fatal(err)
		}
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != len(names) {
		t.Fatalf("ListAccounts = %+v, %v", accounts, err)
	}
	for i, a := range accounts {
		if a.Name != names[i] {
			t.Errorf("accounts[%d] = %s, want %s", i, a.Name, names[i])
		}
	}
}

func TestImportAccountRefusesABadRequest(t *testing.T) {
	for name, tc := range map[string]struct{ account, line, text string }{
		"label":        {"Example Studio", testLine, "[a-z0-9-]+"},
		"no sessionid": {testAccount, "csrftoken=" + testCSRF, "sessionid"},
		"no csrftoken": {testAccount, "sessionid=" + testSession, "csrftoken"},
		"no user id":   {testAccount, "sessionid=fakesessionvalue; csrftoken=" + testCSRF, "ds_user_id"},
		"bare value":   {testAccount, "fakesessionvalue", "does not parse"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.s.ImportAccount(t.Context(), tc.account, tc.line)
			wantStatus(t, err, http.StatusBadRequest)
			if !strings.Contains(err.Error(), tc.text) || strings.Contains(err.Error(), "fakesessionvalue") || strings.Contains(err.Error(), testCSRF) {
				t.Errorf("message = %q", err)
			}
			if n := len(h.fake.sent()); n != 0 {
				t.Errorf("sent %d requests", n)
			}
		})
	}
}

// Each failed import keeps the stored session and the dead mark.
func TestImportAccountErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(t *testing.T) reply
		status int
		text   string
	}{
		"another user": {
			func(t *testing.T) reply {
				return fixture(t, "current_user.json", "9001", "9002", "example.studio", "other.studio")
			},
			http.StatusConflict, `"other.studio" (9002), and account "brand"`,
		},
		"rejected cookie": {func(*testing.T) reply { return loginRequired }, http.StatusUnprocessableEntity, "rejected the cookies"},
		"challenge":       {func(*testing.T) reply { return challenge }, http.StatusUnprocessableEntity, "verification"},
		"rate limit":      {func(*testing.T) reply { return tooMany }, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"action block":    {func(*testing.T) reply { return actionBlock }, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"refusal":         {func(*testing.T) reply { return badRequest }, http.StatusBadGateway, "HTTP 400"},
		"unknown answer":  {func(*testing.T) reply { return reply{status: 200, body: "<html>"} }, http.StatusBadGateway, "user check failed"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.markDead(t)
			h.fake.on(pMe, tc.answer(t))
			before := h.storedCookies(t)

			_, err := h.s.ImportAccount(t.Context(), testAccount, newLine)
			wantStatus(t, err, tc.status)
			if !strings.Contains(err.Error(), tc.text) {
				t.Errorf("message = %q, want %q in it", err, tc.text)
			}
			if got := h.storedCookies(t); !maps.Equal(got, before) {
				t.Errorf("a failed import stored %v", got)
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
		h.markDead(t)
		h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		for _, name := range []string{testAccount, otherAccount} {
			_, err := h.s.ImportAccount(t.Context(), name, newLine)
			if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
				t.Fatalf("err = %v, want internal", err)
			}
		}
		if !h.dead(t) || h.storedCookies(t)["sessionid"] != testSession {
			t.Error("a failed save changed the Account")
		}
		// go-instagram keeps a failed entry in memory, and otherAccount is new.
		accounts, err := h.s.ListAccounts(t.Context())
		if err != nil || len(accounts) != 1 || accounts[0].SaveFailedAt == nil || accounts[0].DeadSince == nil {
			t.Errorf("ListAccounts = %+v, %v", accounts, err)
		}
	})
	t.Run("mark not cleared", func(t *testing.T) {
		h := newHarness(t)
		h.imported(t)
		h.markDead(t)
		h.exec(t, `CREATE TRIGGER fail_clear BEFORE DELETE ON accounts BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		_, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
		if _, ok := errors.AsType[*server.AdminError](err); err == nil || ok {
			t.Errorf("err = %v, want an error that answers 500", err)
		}
	})
}

func TestImportAccountDuringAHoldSendsNothing(t *testing.T) {
	h := newHarness(t)
	h.fake.on(pMe, tooMany, fixture(t, "current_user.json"))
	_, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
	wantStatus(t, err, http.StatusServiceUnavailable)
	if n := h.sentBy(func() { _, err = h.s.ImportAccount(t.Context(), testAccount, testLine) }); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	wantStatus(t, err, http.StatusServiceUnavailable)
}

func TestImportAccountClearsTheDeadMark(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.markDead(t)
	if _, err := h.s.ImportAccount(t.Context(), testAccount, newLine); err != nil {
		t.Fatal(err)
	}
	if h.dead(t) {
		t.Error("the mark stays after a good import")
	}
}

func TestFailedImportShowsNoCookie(t *testing.T) {
	for name, answer := range map[string]reply{
		"echo":    {status: 400, body: `{"status":"fail","message":"echo ` + testSession + ` ` + testCSRF + `"}`},
		"network": {err: errors.New("fake network failure")},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.on(pMe, answer)
			_, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
			if err == nil {
				t.Fatal("the import succeeded")
			}
			logs := h.logs.String()
			if !strings.Contains(logs, "instagram account import failed") {
				t.Errorf("no log line:\n%s", logs)
			}
			for _, v := range []string{testSession, url.QueryEscape(testSession), testCSRF, "fakemidvalue"} {
				if strings.Contains(err.Error(), v) || strings.Contains(logs, v) {
					t.Errorf("err = %v, logs = %s", err, logs)
				}
			}
		})
	}
}

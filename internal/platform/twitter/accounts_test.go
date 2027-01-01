package twitter

import (
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/CappyT/go-twitter/api"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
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

func TestImportAccountStoresTheCookies(t *testing.T) {
	h := newUnconnected(t)
	// http.ParseCookie refuses the value of g_state and strips the quotes of
	// personalization_id.
	line := "Cookie: " + testLine + `; g_state={"i_l":0,"i_p":1}; personalization_id="v1_fake=="; empty=;` + "\n"
	got, err := h.s.ImportAccount(t.Context(), testAccount, line)
	if err != nil || got != testAccount {
		t.Fatalf("ImportAccount = %q, %v", got, err)
	}
	want := map[string]string{
		"auth_token": testToken, "ct0": testCSRF, "lang": "en",
		"g_state": `{"i_l":0,"i_p":1}`, "personalization_id": `"v1_fake=="`,
	}
	if stored := h.storedCookies(t); !maps.Equal(stored, want) {
		t.Errorf("stored cookies = %v, want %v", stored, want)
	}
	if got := h.last().UserAgent; got != api.DefaultUserAgent {
		t.Errorf("User-Agent = %q, want the one that fits the TLS hello", got)
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 1 || accounts[0].Platform != "x" || accounts[0].Name != testAccount {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
}

func TestImportAccountRefusesABadRequest(t *testing.T) {
	for name, tc := range map[string]struct{ account, line, text string }{
		"label":             {"My Account", testLine, "[a-z0-9-]+"},
		"no auth_token":     {testAccount, "ct0=fakesecretvalue", "no auth_token"},
		"no ct0":            {testAccount, "auth_token=fakesecretvalue", "no ct0"},
		"empty ct0":         {testAccount, "auth_token=fakesecretvalue; ct0=", "no ct0"},
		"bare value":        {testAccount, "fakesecretvalue", "no auth_token"},
		"control character": {testAccount, "auth_token=fakesecretvalue; ct0=a\r\nX-Header: b", "control character"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newUnconnected(t)
			_, err := h.s.ImportAccount(t.Context(), tc.account, tc.line)
			wantStatus(t, err, http.StatusBadRequest)
			if !strings.Contains(err.Error(), tc.text) || strings.Contains(err.Error(), "fakesecretvalue") {
				t.Errorf("message = %q", err)
			}
			if n := len(h.fake.Sent()); n != 0 {
				t.Errorf("sent %d requests", n)
			}
		})
	}
}

// Each failed import keeps the stored session and the dead mark.
func TestImportAccountErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		op     string
		answer reply
		status int
		text   string
	}{
		"another user":     {pMe, twittertest.Data("viewer.user_results", bob), http.StatusConflict, `x user "bob" (2), and account "brand" holds user 1`},
		"rejected cookies": {pMe, loginRequired, http.StatusUnprocessableEntity, "rejected the cookies"},
		"locked":           {pMe, locked, http.StatusUnprocessableEntity, "https://x.com/account/access"},
		"suspended":        {pMe, suspended, http.StatusUnprocessableEntity, "appeals"},
		"rate limit":       {pMe, tooMany, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"refusal":          {pMe, twittertest.Failure(400, 214, testToken+" "+newToken), http.StatusBadGateway, "HTTP 400"},
		"old library":      {pMe, outdated, http.StatusBadGateway, "needs an update"},
		"renamed user":     {pMe, twittertest.Data("viewer.user_results", m{"rest_id": "1", "result": m{"__typename": "User", "rest_id": "1", "heart": m{}}}), http.StatusBadGateway, "needs an update"},
		"error page":       {pMe, reply{Status: 404, Body: "<html></html>"}, http.StatusBadGateway, ""},
		"new home page":    {twittertest.Home, reply{Body: "<html></html>"}, http.StatusBadGateway, ""},
		"network":          {pMe, reply{Err: errors.New("fake network failure")}, http.StatusBadGateway, "x unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newUnconnected(t)
			h.imported(t)
			h.markDead(t)
			h.fake.On(tc.op, tc.answer)
			if tc.op == twittertest.Home {
				h.fake.On(pMe, outdated)
			}
			before := h.storedCookies(t)

			_, err := h.s.ImportAccount(t.Context(), testAccount, newLine)
			wantStatus(t, err, tc.status)
			if !strings.Contains(err.Error(), tc.text) || strings.Contains(err.Error(), newToken) {
				t.Errorf("message = %q, want %q in it", err, tc.text)
			}
			if got := h.storedCookies(t); !maps.Equal(got, before) {
				t.Errorf("a failed import stored %v", got)
			}
			if !h.dead(t) {
				t.Error("a failed import cleared the dead mark")
			}
			if logs := h.logs.String(); !strings.Contains(logs, "x account import failed") || strings.Contains(logs, newToken) || strings.Contains(logs, testToken) {
				t.Errorf("logs = %s", logs)
			}
		})
	}
}

func TestImportAccountStateNotSaved(t *testing.T) {
	h := newUnconnected(t)
	h.imported(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	_, err := h.s.ImportAccount(t.Context(), otherAccount, newLine)
	if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
		t.Fatalf("err = %v, want internal", err)
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 1 || accounts[0].SaveFailedAt == nil {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
}

func TestImportAccountClearsTheDeadMark(t *testing.T) {
	h := newUnconnected(t)
	h.imported(t)
	h.markDead(t)
	if _, err := h.s.ImportAccount(t.Context(), testAccount, newLine); err != nil {
		t.Fatal(err)
	}
	if h.dead(t) {
		t.Error("the mark stays after a good import")
	}
}

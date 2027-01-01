package youtube

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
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

func accountNames(t *testing.T, h *harness) []string {
	t.Helper()
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range accounts {
		out = append(out, a.Platform+"/"+a.Name)
	}
	return out
}

func TestImportAccountStoresTheCookies(t *testing.T) {
	h := newHarness(t)
	if got := accountNames(t, h); !slices.Equal(got, []string{"youtube/anonymous"}) {
		t.Errorf("accounts before the import = %v", got)
	}
	got, err := h.s.ImportAccount(t.Context(), testAccount, "Cookie: "+testLine+";\n")
	if err != nil || got != testAccount {
		t.Fatalf("ImportAccount = %q, %v", got, err)
	}
	want := map[string]string{"SAPISID": testSID, "LOGIN_INFO": "fakelogininfo", "SID": "fakesidvalue", "PREF": "f1"}
	if stored := h.storedCookies(t); !maps.Equal(stored, want) {
		t.Errorf("stored cookies = %v, want %v", stored, want)
	}
	if got := accountNames(t, h); !slices.Equal(got, []string{"youtube/anonymous", "youtube/brand"}) {
		t.Errorf("accounts after the import = %v", got)
	}
}

func TestImportAccountRefusesABadRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		account, line string
		status        int
		text          string
	}{
		"anonymous":         {config.AnonymousAccount, testLine, http.StatusMethodNotAllowed, "takes no cookie"},
		"label":             {"My Channel", testLine, http.StatusBadRequest, "[a-z0-9-]+"},
		"no signing cookie": {testAccount, "SID=fakesidvalue", http.StatusBadRequest, "SAPISID"},
		"bare value":        {testAccount, "fakesidvalue", http.StatusBadRequest, "does not parse"},
		"space in a value":  {testAccount, "SAPISID=fakesidvalue x", http.StatusBadRequest, "SAPISID holds a space"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			_, err := h.s.ImportAccount(t.Context(), tc.account, tc.line)
			wantStatus(t, err, tc.status)
			if !strings.Contains(err.Error(), tc.text) || strings.Contains(err.Error(), "fakesidvalue") {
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
		op     string
		answer reply
		status int
		text   string
	}{
		"another channel":  {pMe, accountMenu("Bob", otherChannel), http.StatusConflict, `"Bob" (` + otherChannel + `), and account "brand"`},
		"rejected cookies": {pAccounts, signedOut, http.StatusUnprocessableEntity, "rejected the cookies"},
		"challenge":        {pAccounts, challenge, http.StatusUnprocessableEntity, "verification"},
		"blocked address":  {pAccounts, blocked, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"rate limit":       {pAccounts, tooMany, http.StatusServiceUnavailable, "rate_limited: retry after 2026-12-29T11:04:00Z"},
		"refusal":          {pAccounts, badRequest, http.StatusBadGateway, "HTTP 400"},
		"unknown answer":   {pAccounts, reply{body: "<html>"}, http.StatusBadGateway, "channel check failed"},
		"echo":             {pAccounts, reply{status: 400, body: `{"error":{"message":"` + testSID + ` newsapisidvalue"}}`}, http.StatusBadGateway, "HTTP 400"},
		"network":          {pAccounts, reply{err: errors.New("fake network failure")}, http.StatusBadGateway, "youtube unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.markDead(t)
			h.fake.on(tc.op, tc.answer)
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
			if logs := h.logs.String(); !strings.Contains(logs, "youtube account import failed") || strings.Contains(logs, "newsapisidvalue") || strings.Contains(logs, testSID) {
				t.Errorf("logs = %s", logs)
			}
		})
	}
}

func TestImportAccountWithoutAnActiveChannel(t *testing.T) {
	h := newHarness(t)
	h.fake.on(pAccounts, in(`"contents":[{"accountItem":{"accountName":{"simpleText":"Ada"}}},
		{"accountItem":{"accountName":{"simpleText":"Engines"},"serviceEndpoint":{"pageIdToken":{"pageId":"2002"}}}}]`))
	_, err := h.s.ImportAccount(t.Context(), testAccount, testLine)
	wantStatus(t, err, http.StatusUnprocessableEntity)
	if !strings.Contains(err.Error(), "several youtube channels and none is active") || h.storedCookies(t) != nil {
		t.Errorf("err = %v, stored %v", err, h.storedCookies(t))
	}
}

func TestImportAccountStateNotSaved(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.exec(t, `CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	_, err := h.s.ImportAccount(t.Context(), otherAccount, newLine)
	if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
		t.Fatalf("err = %v, want internal", err)
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 2 || accounts[0].SaveFailedAt != nil || accounts[1].SaveFailedAt == nil {
		t.Errorf("ListAccounts = %+v, %v", accounts, err)
	}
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

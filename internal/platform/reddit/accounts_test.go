package reddit

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/CappyT/go-reddit/gql"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server"
)

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	ae, ok := errors.AsType[*server.AdminError](err)
	if !ok || ae.Status != status {
		t.Fatalf("err = %v, want an AdminError with status %d", err, status)
	}
}

func TestImportAccountStoresRedditSpelling(t *testing.T) {
	h := newHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	got, err := h.s.ImportAccount(t.Context(), "jdoe42", "cookie-a")
	if err != nil || got != "JDoe42" {
		t.Fatalf("ImportAccount = %q, %v; want JDoe42", got, err)
	}
	accounts, err := h.s.ListAccounts(t.Context())
	if err != nil || len(accounts) != 1 || accounts[0].Name != "JDoe42" || accounts[0].Platform != "reddit" {
		t.Fatalf("ListAccounts = %+v, %v", accounts, err)
	}
}

func TestImportAccountErrors(t *testing.T) {
	tests := map[string]struct {
		mint   *reddittest.Response
		cookie string
		status int
	}{
		"another user":     {cookie: "cookie-b", status: http.StatusConflict},
		"rejected cookie":  {cookie: "unknown", status: http.StatusUnprocessableEntity},
		"reddit 503":       {cookie: "cookie-a", mint: &reddittest.Response{Status: 503}, status: http.StatusBadGateway},
		"reddit 429":       {cookie: "cookie-a", mint: &reddittest.Response{Status: 429}, status: http.StatusBadGateway},
		"no session reply": {cookie: "cookie-a", mint: &reddittest.Response{Status: 400, Body: `{"error":{"code":"NO_SESSION_COOKIE"}}`}, status: http.StatusUnprocessableEntity},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.SetCookieUser("cookie-a", "JDoe42")
			h.fake.SetCookieUser("cookie-b", "Other")
			h.fake.SetMint(tc.mint)
			_, err := h.s.ImportAccount(t.Context(), "JDoe42", tc.cookie)
			wantStatus(t, err, tc.status)
			if accounts, _ := h.s.ListAccounts(t.Context()); len(accounts) != 0 {
				t.Errorf("a failed import stored %+v", accounts)
			}
		})
	}
}

func TestImportAccountClearsDeadMark(t *testing.T) {
	h := newHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	if _, err := h.s.ImportAccount(t.Context(), "JDoe42", "cookie-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.MarkDead(t.Context(), platform, "JDoe42", "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince == nil {
		t.Fatal("ListAccounts does not show the dead mark")
	}
	if _, err := h.s.ImportAccount(t.Context(), "JDoe42", "cookie-a"); err != nil {
		t.Fatal(err)
	}
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince != nil {
		t.Errorf("dead mark kept after the import: %v", accounts[0].DeadSince)
	}
	if _, err := h.s.Session(t.Context(), "JDoe42"); err != nil {
		t.Errorf("Session after the import: %v", err)
	}
}

func TestRejectionFromBeforeAnImportDoesNotMarkDead(t *testing.T) {
	h := newHarness(t)
	h.fake.SetCookieUser("cookie-old", "JDoe42")
	h.fake.SetCookieUser("cookie-new", "JDoe42")
	if _, err := h.s.ImportAccount(t.Context(), "JDoe42", "cookie-old"); err != nil {
		t.Fatal(err)
	}

	gen := h.s.Generation("JDoe42") // a call starts with the old cookie
	if _, err := h.s.ImportAccount(t.Context(), "JDoe42", "cookie-new"); err != nil {
		t.Fatal(err)
	}
	err := h.s.Check(t.Context(), "JDoe42", gen, gql.ErrNotAuthenticated) // the old call fails
	wantCode(t, err, CodeUpstream)

	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince != nil {
		t.Fatalf("a rejection of the replaced cookie marked the Account dead at %v", accounts[0].DeadSince)
	}
	if _, err := h.s.Session(t.Context(), "JDoe42"); err != nil {
		t.Errorf("Session after the import: %v", err)
	}

	// A rejection from a call that began after the import still marks.
	err = h.s.Check(t.Context(), "JDoe42", h.s.Generation("JDoe42"), gql.ErrNotAuthenticated)
	wantCode(t, err, CodeNeedsImport)
}

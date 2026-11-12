package mail

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/server"
)

func TestListAccountsShowsTheRejectedKeyMark(t *testing.T) {
	clock := newFakeClock()
	f := newFixture(t, nil, clock)
	rows, err := f.a.ListAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Platform != "mail" || rows[0].Name != "agents" || rows[0].DeadSince != nil || rows[0].SaveFailedAt != nil {
		t.Fatalf("rows = %+v", rows)
	}

	f.srv.SetToken("rotated-in-stalwart")
	if _, err := mailboxes(t.Context(), f.call("mail_search")); err == nil {
		t.Fatal("no error")
	}
	rows, err = f.a.ListAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].DeadSince == nil || !rows[0].DeadSince.Equal(clock.Now()) {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestImportAccountIsRefusedWith405(t *testing.T) {
	f := newFixture(t, nil, nil)
	_, err := f.a.ImportAccount(t.Context(), "agents", "cookie")
	ae, ok := errors.AsType[*server.AdminError](err)
	if !ok || ae.Status != http.StatusMethodNotAllowed || ae.Msg != "mail accounts take their API key from the environment" {
		t.Fatalf("err = %v", err)
	}

	h := server.NewAdminHandler(map[string]server.AccountAdmin{"mail": f.a}, slog.New(slog.DiscardHandler))
	req := httptest.NewRequest(http.MethodPost, "/accounts/mail/agents", strings.NewReader("not-empty"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), "take their API key from the environment") {
		t.Fatalf("admin answer = %d %s", rec.Code, rec.Body.String())
	}
}

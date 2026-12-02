package amazon

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/server"
)

func TestListAccountsReturnsOneRowPerStorefront(t *testing.T) {
	f := newFixture(t, nil)
	rows, err := f.a.ListAccounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0] != (server.Account{Platform: "amazon", Name: "it"}) {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestImportAccountIsRefusedWith405(t *testing.T) {
	f := newFixture(t, nil)
	_, err := f.a.ImportAccount(t.Context(), "it", "cookie")
	ae, ok := errors.AsType[*server.AdminError](err)
	if !ok || ae.Status != http.StatusMethodNotAllowed || ae.Msg != "amazon accounts are anonymous and take no cookie" {
		t.Fatalf("err = %v", err)
	}

	h := server.NewAdminHandler(map[string]server.AccountAdmin{"amazon": f.a}, slog.New(slog.DiscardHandler))
	req := httptest.NewRequest(http.MethodPost, "/accounts/amazon/it", strings.NewReader("not-empty"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Body.String(), "amazon accounts are anonymous") {
		t.Fatalf("admin answer = %d %s", rec.Code, rec.Body.String())
	}
}

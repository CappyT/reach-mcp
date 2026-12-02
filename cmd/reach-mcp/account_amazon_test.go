package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/amazon"
	"github.com/CappyT/reach-mcp/internal/server"
)

// newAmazonAdminSocket serves the admin socket in the test process with the
// Amazon adapter, and returns the socket path.
func newAmazonAdminSocket(t *testing.T) string {
	t.Helper()
	adapter, err := amazon.NewAdapter(config.Amazon{
		Accounts: []config.AmazonAccount{{Name: "it", Marketplace: "IT"}},
	}, config.DefaultLimits, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "admin.sock")
	ln, err := server.ListenAdmin(socket)
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Server{Handler: server.NewAdminHandler(map[string]server.AccountAdmin{"amazon": adapter}, slog.New(slog.DiscardHandler))}
	go admin.Serve(ln)
	t.Cleanup(func() { admin.Close() })
	return socket
}

func TestAccountListShowsAnAmazonAccount(t *testing.T) {
	socket := newAmazonAdminSocket(t)
	var out strings.Builder
	if err := runAccount(t.Context(), []string{"list", "--admin-socket", socket}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var got []server.Account
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("list output %q: %v", out.String(), err)
	}
	if len(got) != 1 || got[0].Platform != "amazon" || got[0].Name != "it" || got[0].DeadSince != nil {
		t.Fatalf("list = %s", out.String())
	}
}

func TestAccountImportOfAnAmazonAccountIsRefused(t *testing.T) {
	socket := newAmazonAdminSocket(t)
	err := runAccount(t.Context(), []string{"import", "amazon", "--account", "it", "--admin-socket", socket},
		strings.NewReader("session-id=258-1234567-7654321"), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "amazon accounts are anonymous and take no cookie (HTTP 405)") {
		t.Fatalf("err = %v", err)
	}
}

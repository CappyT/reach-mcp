package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/mail"
	"github.com/CappyT/reach-mcp/internal/server"
)

// newMailAdminSocket serves the admin socket in the test process with the
// mail adapter on a fake Stalwart, and returns the socket path.
func newMailAdminSocket(t *testing.T) string {
	t.Helper()
	srv := jmaptest.New(t)
	adapter, err := mail.NewAdapter(config.Mail{
		SessionURL: srv.SessionURL(),
		Accounts: []config.MailAccount{{
			Name: "agents", Address: jmaptest.DefaultUsername, APIKeyEnv: "MAIL_API_KEY", MaskedQuota: 50,
		}},
	}, config.DefaultLimits, map[string]string{"agents": jmaptest.DefaultToken}, nil, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "admin.sock")
	ln, err := server.ListenAdmin(socket)
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Server{Handler: server.NewAdminHandler(map[string]server.AccountAdmin{"mail": adapter}, slog.New(slog.DiscardHandler))}
	go admin.Serve(ln)
	t.Cleanup(func() { admin.Close() })
	return socket
}

func TestAccountListShowsAMailAccount(t *testing.T) {
	socket := newMailAdminSocket(t)
	var out strings.Builder
	if err := runAccount(t.Context(), []string{"list", "--admin-socket", socket}, strings.NewReader(""), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var got []server.Account
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("list output %q: %v", out.String(), err)
	}
	if len(got) != 1 || got[0].Platform != "mail" || got[0].Name != "agents" || got[0].DeadSince != nil {
		t.Fatalf("list = %s", out.String())
	}
}

func TestAccountImportOfAMailAccountIsRefused(t *testing.T) {
	socket := newMailAdminSocket(t)
	err := runAccount(t.Context(), []string{"import", "mail", "--account", "agents", "--admin-socket", socket},
		strings.NewReader("some-key"), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "mail accounts take their API key from the environment (HTTP 405)") {
		t.Fatalf("err = %v", err)
	}
}

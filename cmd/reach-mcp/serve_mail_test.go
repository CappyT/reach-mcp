package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/go-jmap/jmaptest"
)

const mailAPIKey = "stalwart-api-key-for-the-serve-test"

func mailSection(srv *jmaptest.Server) string {
	return `mail:
  session_url: ` + srv.SessionURL() + `
  accounts:
    - name: agents
      address: ` + jmaptest.DefaultUsername + `
      api_key_env: MAIL_API_KEY
      masked_quota: 50`
}

func mailGetenv(name string) string {
	if name == "MAIL_API_KEY" {
		return mailAPIKey
	}
	return ""
}

func startServeWithMail(t *testing.T, srv *jmaptest.Server) *serveHarness {
	t.Helper()
	srv.SetToken(mailAPIKey)
	return startServeWith(t, serveSetup{
		mail:     mailSection(srv),
		accounts: "[reddit/JDoe42, mail/agents]",
		toolsets: "[read, addresses]",
		getenv:   mailGetenv,
		logLevel: slog.LevelDebug,
	})
}

func TestServeRefusesAMailAccountWithoutAKey(t *testing.T) {
	srv := jmaptest.New(t)
	t.Setenv("MAIL_API_KEY", "")
	os.Unsetenv("MAIL_API_KEY")
	for name, getenv := range map[string]func(string) string{
		"unset": nil,
		"empty": func(string) string { return "" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			o := serveOptions{
				Config:      serveConfig(t, dir, serveSetup{mail: mailSection(srv), accounts: "[mail/agents]"}),
				DB:          filepath.Join(dir, "reach.db"),
				AdminSocket: filepath.Join(dir, "admin.sock"),
				Listen:      "127.0.0.1:0",
			}
			err := runServe(context.Background(), o, serveDeps{logOut: io.Discard, getenv: getenv})
			if err == nil || !strings.Contains(err.Error(), `"agents"`) || !strings.Contains(err.Error(), "MAIL_API_KEY") {
				t.Fatalf("err = %v, want the Account and the variable", err)
			}
		})
	}
}

func TestServeWithoutMailBuildsNoMailAdapter(t *testing.T) {
	h := startServe(t)
	var out strings.Builder
	err := runAccountList(t.Context(), accountListOptions{AdminSocket: h.socket}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "mail") {
		t.Errorf("account list shows a mail row:\n%s", out.String())
	}
	res, err := h.connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "mail_") {
			t.Errorf("tools/list holds %s", tool.Name)
		}
	}
}

func TestServeWithMailListsTheAccountAndKeepsTheKeyOutOfTheLogs(t *testing.T) {
	srv := jmaptest.New(t)
	h := startServeWithMail(t, srv)
	var out strings.Builder
	if err := runAccountList(t.Context(), accountListOptions{AdminSocket: h.socket}, &out); err != nil {
		t.Fatal(err)
	}
	var rows []struct{ Platform, Name string }
	if err := json.Unmarshal([]byte(out.String()), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Platform != "mail" || rows[0].Name != "agents" {
		t.Errorf("account list = %s", out.String())
	}
	if strings.Contains(h.logs.String(), mailAPIKey) {
		t.Errorf("the logs hold the API key:\n%s", h.logs.String())
	}
}

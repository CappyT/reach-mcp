package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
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

func startServeWithMail(t *testing.T, srv *jmaptest.Server, toolsets string) *serveHarness {
	t.Helper()
	srv.SetToken(mailAPIKey)
	return startServeWith(t, serveSetup{
		mail:     mailSection(srv),
		accounts: "[reddit/JDoe42, mail/agents]",
		toolsets: toolsets,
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
	h := startServeWithMail(t, srv, "[read, addresses]")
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

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "mail_") {
			names = append(names, tool.Name)
		}
	}
	slices.Sort(names)
	return names
}

func TestServeMailToolsReachStalwartWithoutLoggingTheKey(t *testing.T) {
	srv := jmaptest.New(t)
	srv.AddMessage(jmaptest.Message{Subject: "Welcome", Text: "private message text"})
	h := startServeWithMail(t, srv, "[read, addresses]")
	cs := h.connect(t)
	want := []string{"mail_create_address", "mail_disable_address", "mail_get_messages", "mail_list_addresses", "mail_search"}
	if got := toolNames(t, cs); !slices.Equal(got, want) {
		t.Fatalf("mail tools = %v, want %v", got, want)
	}
	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			t.Fatalf("%s failed: %s", name, text)
		}
		return text
	}
	if text := call("mail_search", map[string]any{}); !strings.Contains(text, `"subject":"Welcome"`) {
		t.Errorf("mail_search = %s", text)
	}
	call("mail_get_messages", map[string]any{"ids": []string{"m1"}})
	call("mail_create_address", map[string]any{"description": "serve test"})
	if m := srv.Masked(); len(m) != 1 || m[0].Description != "[claude-code] serve test" {
		t.Errorf("masked = %+v", m)
	}
	call("mail_list_addresses", map[string]any{})
	logs := h.logs.String()
	if !strings.Contains(logs, `"msg":"mail call"`) {
		t.Errorf("no mail call line in the logs:\n%s", logs)
	}
	for _, secret := range []string{mailAPIKey, "private message text", "Welcome"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the logs hold %q", secret)
		}
	}
}

func TestServeMailReadGrantOmitsTheAddressTools(t *testing.T) {
	srv := jmaptest.New(t)
	h := startServeWithMail(t, srv, "[read]")
	cs := h.connect(t)
	if got, want := toolNames(t, cs), []string{"mail_get_messages", "mail_search"}; !slices.Equal(got, want) {
		t.Fatalf("mail tools = %v, want %v", got, want)
	}
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "mail_create_address", Arguments: map[string]any{"description": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || text != "outside_grant: tool mail_create_address needs Toolset addresses" {
		t.Errorf("got %v %q", res.IsError, text)
	}
	if len(srv.Masked()) != 0 {
		t.Error("an address was created")
	}
}

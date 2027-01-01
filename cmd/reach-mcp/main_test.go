package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestHelpListsTheCommands(t *testing.T) {
	var out strings.Builder
	if err := run(t.Context(), []string{"--help"}, &out, io.Discard); err != nil {
		t.Fatalf("run --help: %v", err)
	}
	for _, cmd := range []string{"serve", "account import", "account login", "account list", "token hash"} {
		if !strings.Contains(out.String(), "\n  "+cmd+" ") {
			t.Errorf("usage does not list %q:\n%s", cmd, out.String())
		}
	}
}

func TestServeDefaults(t *testing.T) {
	got, err := parseServe(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := serveOptions{
		Config:      "/etc/reach-mcp/config.yaml",
		DB:          "/data/reach.db",
		AdminSocket: "/run/reach-mcp/admin.sock",
		Listen:      ":8080",
		LogLevel:    slog.LevelInfo,
	}
	if got != want {
		t.Errorf("serve defaults = %+v, want %+v", got, want)
	}
}

func TestAccountImportFlagsAfterThePlatform(t *testing.T) {
	got, err := parseAccountImport([]string{"reddit", "--account", "JDoe42"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := accountImportOptions{
		Platform:    "reddit",
		Account:     "JDoe42",
		AdminSocket: "/run/reach-mcp/admin.sock",
	}
	if got != want {
		t.Errorf("account import = %+v, want %+v", got, want)
	}

	got, err = parseAccountImport([]string{"--cookie-file", "c", "reddit", "--account", "a"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got.CookieFile != "c" || got.Platform != "reddit" {
		t.Errorf("flags before the platform: %+v", got)
	}
}

func TestAccountListDefaults(t *testing.T) {
	got, err := parseAccountList(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if got.AdminSocket != "/run/reach-mcp/admin.sock" {
		t.Errorf("account list --admin-socket default = %q", got.AdminSocket)
	}
}

func TestArgumentErrors(t *testing.T) {
	tests := map[string]struct {
		args []string
		want string
	}{
		"no command":              {nil, "a command is required"},
		"unknown command":         {[]string{"nope"}, "unknown command"},
		"import without account":  {[]string{"account", "import", "reddit"}, "--account is required"},
		"import without platform": {[]string{"account", "import", "--account", "a"}, "exactly one platform"},
		"import two platforms":    {[]string{"account", "import", "reddit", "linkedin", "--account", "a"}, "exactly one platform"},
		"login without account":   {[]string{"account", "login", "telegram"}, "--account is required"},
		"login with cookies":      {[]string{"account", "login", "reddit", "--account", "a"}, "the only platform is telegram"},
		"account without sub":     {[]string{"account"}, "a subcommand is required"},
		"token without hash":      {[]string{"token"}, "the only subcommand is hash"},
		"token hash with args":    {[]string{"token", "hash", "x"}, "takes no arguments"},
		"serve with args":         {[]string{"serve", "x"}, "unexpected arguments"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := run(t.Context(), tc.args, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

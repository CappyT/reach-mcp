package config

import (
	"strings"
	"testing"
	"time"
)

const (
	digestA = "1111111111111111111111111111111111111111111111111111111111111111"
	digestB = "2222222222222222222222222222222222222222222222222222222222222222"
)

func TestParseValid(t *testing.T) {
	c, err := Parse(strings.NewReader(`
clients:
  - name: claude-code
    token_sha256: "` + digestA + `"
    accounts: ["reddit/JDoe42", "reddit/Other"]
    default_accounts:
      reddit: JDoe42
    toolsets: [read]
  - name: watcher
    token_sha256: "` + digestB + `"
limits:
  max_wait: 3s
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Clients) != 2 {
		t.Fatalf("clients = %d, want 2", len(c.Clients))
	}
	cc := c.Clients[0]
	if cc.Name != "claude-code" || cc.TokenSHA256 != digestA {
		t.Errorf("client = %+v", cc)
	}
	if want := (AccountRef{"reddit", "Other"}); cc.Accounts[1] != want {
		t.Errorf("accounts[1] = %v, want %v", cc.Accounts[1], want)
	}
	if cc.DefaultAccounts["reddit"] != "JDoe42" || cc.Toolsets[0] != "read" {
		t.Errorf("grant = %+v", cc)
	}
	want := DefaultLimits
	want.MaxWait = 3 * time.Second
	if c.Limits != want {
		t.Errorf("limits = %+v, want %+v", c.Limits, want)
	}
}

func TestParseRejects(t *testing.T) {
	client := func(extra string) string {
		return "clients:\n  - name: claude-code\n    token_sha256: \"" + digestA + "\"\n" + extra
	}
	tests := map[string]struct {
		yaml string
		want string
	}{
		"unknown top-level key": {"clientz: []\n", "field clientz not found"},
		"unknown client key":    {client("    tokens: [x]\n"), "field tokens not found"},
		"unknown limits key":    {"limits:\n  rate: 1\n", "field rate not found"},
		"duplicate client name": {client("  - name: claude-code\n    token_sha256: \"" + digestB + "\"\n"), "duplicate name"},
		"unknown toolset":       {client("    toolsets: [publish]\n"), `unknown toolset "publish"`},
		"account without slash": {client("    accounts: [JDoe42]\n"), `"JDoe42" is not <platform>/<account>`},
		"account empty name":    {client("    accounts: [reddit/]\n"), "is not <platform>/<account>"},
		"account two slashes":   {client("    accounts: [reddit/a/b]\n"), "is not <platform>/<account>"},
		"unknown platform":      {client("    accounts: [Reddit/JDoe42]\n"), "unknown platform"},
		"space in account":      {client("    accounts: [\"reddit/ JDoe42\"]\n"), "is not <platform>/<account>"},
		"two documents":         {client("    accounts: [reddit/JDoe42]\n") + "---\nbogus: 1\n", "more than one YAML document"},
		"default outside grant": {client("    accounts: [reddit/JDoe42]\n    default_accounts: {reddit: other}\n"), "default account reddit/other is not in accounts"},
		"default without account": {
			client("    default_accounts: {reddit: JDoe42}\n"), "default account reddit/JDoe42 is not in accounts",
		},
		"missing default": {client("    accounts: [reddit/a, reddit/b]\n"), `2 accounts on platform "reddit" need a default_accounts entry`},
		"bad client name": {"clients:\n  - name: Claude\n    token_sha256: \"" + digestA + "\"\n", "does not match"},
		"bad digest":      {"clients:\n  - name: a\n    token_sha256: abc\n", "not 64 lowercase hex"},
		"shared digest":   {client("  - name: other\n    token_sha256: \"" + digestA + "\"\n"), `same as client "claude-code"`},
		"negative limit":  {"limits:\n  burst: -1\n", "must not be negative"},
		"empty document":  {"", "empty"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

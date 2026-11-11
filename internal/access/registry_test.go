package access

import (
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
)

func TestRegistryRejectsDuplicates(t *testing.T) {
	stub := Tool{Name: "reddit_stub", Platform: "reddit", Toolset: "read"}
	if _, err := NewRegistry(stub, stub); err == nil {
		t.Fatal("no error for a duplicate tool")
	}
}

func TestAllowsTool(t *testing.T) {
	stub := Tool{Name: "reddit_stub", Platform: "reddit", Toolset: "read"}
	acct := []config.AccountRef{{Platform: "reddit", Name: "JDoe42"}}
	tests := map[string]struct {
		c    config.Client
		want bool
	}{
		"toolset and account": {config.Client{Accounts: acct, Toolsets: []string{"read"}}, true},
		"no toolset":          {config.Client{Accounts: acct}, false},
		"no account":          {config.Client{Toolsets: []string{"read"}}, false},
		"account elsewhere": {config.Client{
			Accounts: []config.AccountRef{{Platform: "linkedin", Name: "x"}}, Toolsets: []string{"read"},
		}, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if got := NewGrant(tc.c).AllowsTool(stub); got != tc.want {
				t.Errorf("AllowsTool = %v, want %v", got, tc.want)
			}
		})
	}
}

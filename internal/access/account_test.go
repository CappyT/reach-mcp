package access

import (
	"errors"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
)

func TestResolveAccount(t *testing.T) {
	single := NewGrant(config.Client{
		Name:     "claude-code",
		Accounts: []config.AccountRef{{Platform: "reddit", Name: "JDoe42"}},
	})
	multi := NewGrant(config.Client{
		Name: "watcher",
		Accounts: []config.AccountRef{
			{Platform: "reddit", Name: "JDoe42"},
			{Platform: "reddit", Name: "Alt"},
		},
		DefaultAccounts: map[string]string{"reddit": "Alt"},
	})
	tests := map[string]struct {
		g         *Grant
		requested string
		want      string
		wantErr   string
	}{
		"only account":    {single, "", "JDoe42", ""},
		"default account": {multi, "", "Alt", ""},
		"given account":   {multi, "JDoe42", "JDoe42", ""},
		"outside grant":   {single, "other", "", "outside_grant: account reddit/other"},
		"case must match": {single, "jdoe42", "", "outside_grant: account reddit/jdoe42"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			got, err := tc.g.ResolveAccount("reddit", tc.requested)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr || !errors.Is(err, ErrOutsideGrant) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestResolveAccountAsksWhichOfSeveral(t *testing.T) {
	g := NewGrant(config.Client{Name: "local", Accounts: []config.AccountRef{
		{Platform: "reddit", Name: "JDoe42"}, {Platform: "reddit", Name: "Alt"},
	}})
	_, err := g.ResolveAccount("reddit", "")
	if want := "invalid_argument: account is required on platform reddit: one of JDoe42, Alt"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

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

func TestAnonymousAccount(t *testing.T) {
	public := Tool{Name: "youtube_search", Platform: "youtube", Toolset: "read", Public: true}
	feed := Tool{Name: "youtube_get_feed", Platform: "youtube", Toolset: "read"}
	post := Tool{Name: "youtube_create_post", Platform: "youtube", Toolset: "publish", Write: true, NeedsApproval: true}
	anonymous, main, other := config.AccountRef{Platform: "youtube", Name: "anonymous"}, config.AccountRef{Platform: "youtube", Name: "main"}, config.AccountRef{Platform: "youtube", Name: "other"}
	grant := func(defaults map[string]string, accounts ...config.AccountRef) *Grant {
		writes := map[config.AccountRef][]string{}
		for _, a := range accounts {
			writes[a] = []string{post.Name}
		}
		return NewGrant(config.Client{Accounts: accounts, Toolsets: []string{"read", "publish"}, DefaultAccounts: defaults, Writes: writes})
	}
	for name, tc := range map[string]struct {
		g *Grant
		// sees is whether the Client sees the tools of an Account of the Owner.
		sees bool
		// public and account are the Account of a call without an account
		// argument, or "" for an error.
		public, account string
	}{
		"no account":        {grant(nil), false, "", ""},
		"anonymous only":    {grant(nil, anonymous), false, "anonymous", "anonymous"},
		"owner only":        {grant(nil, main), true, "anonymous", "main"},
		"both":              {grant(nil, anonymous, main), true, "anonymous", "main"},
		"two of the owner":  {grant(nil, anonymous, main, other), true, "anonymous", ""},
		"default of owner":  {grant(map[string]string{"youtube": "other"}, anonymous, main, other), true, "anonymous", "other"},
		"default anonymous": {grant(map[string]string{"youtube": "anonymous"}, anonymous, main), true, "anonymous", "anonymous"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.g.AllowsTool(feed); got != tc.sees {
				t.Errorf("AllowsTool(feed) = %v, want %v", got, tc.sees)
			}
			if got := tc.g.AllowsTool(post); got != tc.sees {
				t.Errorf("AllowsTool(post) = %v, want %v", got, tc.sees)
			}
			if got := tc.g.AllowsTool(public); got != (tc.public != "") {
				t.Errorf("AllowsTool(search) = %v", got)
			}
			if got, err := tc.g.AccountFor(public, ""); got != tc.public || (err == nil) != (tc.public != "") {
				t.Errorf("search runs as %q, %v, want %q", got, err, tc.public)
			}
			if got, err := tc.g.AccountFor(feed, ""); got != tc.account || (err == nil) != (tc.account != "") {
				t.Errorf("feed runs as %q, %v, want %q", got, err, tc.account)
			}
		})
	}
	err := grant(nil, anonymous, main).CheckAccount(feed, "anonymous")
	if want := "invalid_argument: youtube_get_feed needs an Account of the Owner, and youtube/anonymous has no login"; err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

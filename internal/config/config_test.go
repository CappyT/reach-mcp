package config

import (
	"slices"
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

func TestParseValidInstagramGrant(t *testing.T) {
	c, err := Parse(strings.NewReader("clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n    accounts: [instagram/brand]\n    toolsets: [read]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (AccountRef{"instagram", "brand"}); c.Clients[0].Accounts[0] != want {
		t.Errorf("accounts[0] = %v, want %v", c.Clients[0].Accounts[0], want)
	}
}

func TestParseValidLinkedInGrant(t *testing.T) {
	c, err := Parse(strings.NewReader("clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n    accounts: [linkedin/jane-doe]\n    toolsets: [read]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (AccountRef{"linkedin", "jane-doe"}); c.Clients[0].Accounts[0] != want {
		t.Errorf("accounts[0] = %v, want %v", c.Clients[0].Accounts[0], want)
	}
}

const mailAccount = `    - name: agents
      address: agents@example.test
      api_key_env: MAIL_API_KEY
      masked_quota: 50
`

func mailAccountTwo(name, address, env string) string {
	return "    - name: " + name + "\n      address: " + address + "\n      api_key_env: " + env + "\n      masked_quota: 5\n"
}

// mailConfig returns a config with a mail section that holds accounts, and
// one Client that carries clientExtra.
func mailConfig(accounts, clientExtra string) string {
	return "mail:\n  session_url: https://post.example/jmap/session\n  accounts:\n" + accounts +
		"clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n" + clientExtra
}

func TestParseValidMail(t *testing.T) {
	c, err := Parse(strings.NewReader(mailConfig(mailAccount+mailAccountTwo("other", "other@example.test", "OTHER_KEY"),
		"    accounts: [\"reddit/JDoe42\", \"mail/agents\", \"mail/other\"]\n    default_accounts: {mail: agents}\n    toolsets: [read, addresses]\n")))
	if err != nil {
		t.Fatal(err)
	}
	want := Mail{
		SessionURL: "https://post.example/jmap/session",
		Accounts: []MailAccount{
			{Name: "agents", Address: "agents@example.test", APIKeyEnv: "MAIL_API_KEY", MaskedQuota: 50},
			{Name: "other", Address: "other@example.test", APIKeyEnv: "OTHER_KEY", MaskedQuota: 5},
		},
	}
	if c.Mail == nil || c.Mail.SessionURL != want.SessionURL || !slices.Equal(c.Mail.Accounts, want.Accounts) {
		t.Fatalf("mail = %+v, want %+v", c.Mail, want)
	}
	cl := c.Clients[0]
	if !slices.Equal(cl.Toolsets, []string{"read", "addresses"}) || cl.Accounts[2] != (AccountRef{"mail", "other"}) {
		t.Errorf("client = %+v", cl)
	}
}

func TestParseValidMailBounds(t *testing.T) {
	for name, tc := range map[string]struct{ url, quota string }{
		"http for tests": {"http://127.0.0.1:8080/jmap/session", "1"},
		"http localhost": {"http://localhost:8080/jmap/session", "1"},
		"top quota":      {"https://post.example/jmap/session", "10000"},
	} {
		t.Run(name, func(t *testing.T) {
			accounts := strings.Replace(mailAccount, "masked_quota: 50", "masked_quota: "+tc.quota, 1)
			y := strings.Replace(mailConfig(accounts, ""), "https://post.example/jmap/session", tc.url, 1)
			if _, err := Parse(strings.NewReader(y)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestParseWithoutMail(t *testing.T) {
	c, err := Parse(strings.NewReader("clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n    accounts: [reddit/JDoe42]\n    toolsets: [read]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mail != nil {
		t.Errorf("mail = %+v, want nil", c.Mail)
	}
}

const amazonSection = "amazon:\n  accounts:\n    - name: it\n      marketplace: IT\n"

// amazonConfig returns a config with the given amazon section text and one
// Client that carries clientExtra.
func amazonConfig(section, clientExtra string) string {
	return section + "clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n" + clientExtra
}

const approvalsSection = `  public_url: https://reach.example.test
  ntfy:
    url: https://ntfy.example.test
    topic: reach_mcp-1
    token_env: NTFY_TOKEN
`

func TestParseValidAmazon(t *testing.T) {
	c, err := Parse(strings.NewReader(amazonConfig(amazonSection, "    accounts: [reddit/JDoe42, amazon/it]\n    default_accounts: {amazon: it}\n    toolsets: [read]\n")))
	if err != nil {
		t.Fatal(err)
	}
	want := []AmazonAccount{{Name: "it", Marketplace: "IT"}}
	if c.Amazon == nil || !slices.Equal(c.Amazon.Accounts, want) {
		t.Fatalf("amazon = %+v, want %+v", c.Amazon, want)
	}
	if c.Clients[0].Accounts[1] != (AccountRef{"amazon", "it"}) {
		t.Errorf("accounts = %v", c.Clients[0].Accounts)
	}
}

func TestParseWithoutAmazon(t *testing.T) {
	for name, y := range map[string]string{
		"no grant":         amazonConfig("", "    accounts: [reddit/JDoe42]\n"),
		"no client at all": "limits:\n  burst: 5\n",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Parse(strings.NewReader(y))
			if err != nil {
				t.Fatal(err)
			}
			if c.Amazon != nil {
				t.Errorf("amazon = %+v, want nil", c.Amazon)
			}
		})
	}
}

func TestParseValidWrites(t *testing.T) {
	c, err := Parse(strings.NewReader("approvals:\n" + approvalsSection + "clients:\n  - name: watcher\n    token_sha256: \"" + digestA + "\"\n" +
		"    accounts: [linkedin/jane-doe]\n    toolsets: [read, dm, publish]\n    writes:\n      linkedin/jane-doe: [linkedin_send_message]\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Approvals{PublicURL: "https://reach.example.test", Ntfy: Ntfy{URL: "https://ntfy.example.test", Topic: "reach_mcp-1", TokenEnv: "NTFY_TOKEN"}}
	if c.Approvals == nil || *c.Approvals != want {
		t.Errorf("approvals = %+v, want %+v", c.Approvals, want)
	}
	got := c.Clients[0].Writes
	if tools := got[AccountRef{"linkedin", "jane-doe"}]; len(got) != 1 || !slices.Equal(tools, []string{"linkedin_send_message"}) {
		t.Errorf("writes = %v, want linkedin_send_message on linkedin/jane-doe", got)
	}
}

func TestParseYouTubeGrants(t *testing.T) {
	for accounts, ok := range map[string]bool{
		"[youtube/anonymous]":                                             true,
		"[youtube/anonymous, youtube/brand]":                              true,
		"[youtube/anonymous, youtube/a, youtube/b]":                       false,
		"[reddit/anonymous, reddit/a]":                                    false,
		"[youtube/anonymous]\n    default_accounts: {youtube: anonymous}": true,
	} {
		_, err := Parse(strings.NewReader(amazonConfig("", "    accounts: "+accounts+"\n")))
		if ok != (err == nil) || !ok && !strings.Contains(err.Error(), "2 accounts on platform") {
			t.Errorf("accounts %s: err = %v, want ok %v", accounts, err, ok)
		}
	}
}

func TestParseRedditGrantNeedsNoDefinedAccount(t *testing.T) {
	y := mailConfig(mailAccount, "    accounts: [reddit/NotImportedYet, mail/agents]\n    default_accounts: {reddit: NotImportedYet}\n")
	if _, err := Parse(strings.NewReader(y)); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejects(t *testing.T) {
	client := func(extra string) string {
		return "clients:\n  - name: claude-code\n    token_sha256: \"" + digestA + "\"\n" + extra
	}
	approvals := func(old, replacement string) string {
		return "approvals:\n" + strings.Replace(approvalsSection, old, replacement, 1)
	}
	tests := map[string]struct {
		yaml string
		want string
	}{
		"unknown top-level key": {"clientz: []\n", "field clientz not found"},
		"unknown client key":    {client("    tokens: [x]\n"), "field tokens not found"},
		"unknown limits key":    {"limits:\n  rate: 1\n", "field rate not found"},
		"duplicate client name": {client("  - name: claude-code\n    token_sha256: \"" + digestB + "\"\n"), "duplicate name"},
		"unknown toolset":       {client("    toolsets: [nope]\n"), `unknown toolset "nope"`},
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

		"mail grant without mail section": {client("    accounts: [mail/agents]\n"), "account mail/agents: the config has no mail section"},
		"mail grant of undefined account": {mailConfig(mailAccount, "    accounts: [mail/other]\n"), `account mail/other: the mail section defines no account "other"`},
		"unknown mail key":                {"mail:\n  session_url: https://post.example/jmap/session\n  host: x\n", "field host not found"},
		"unknown mail account key":        {mailConfig(mailAccount+"      key: x\n", ""), "field key not found"},
		"empty mail section":              {"mail: {}\n", "session_url"},
		"missing session_url":             {"mail:\n  accounts:\n" + mailAccount, "session_url"},
		"relative session_url":            {"mail:\n  session_url: /jmap/session\n  accounts:\n" + mailAccount, "session_url"},
		"ftp session_url":                 {"mail:\n  session_url: ftp://post.example/jmap/session\n  accounts:\n" + mailAccount, "session_url"},
		"http to a remote host":           {"mail:\n  session_url: http://post.example/jmap/session\n  accounts:\n" + mailAccount, "loopback"},
		"hostless session_url":            {"mail:\n  session_url: https:///jmap/session\n  accounts:\n" + mailAccount, "session_url"},
		"no mail accounts":                {"mail:\n  session_url: https://post.example/jmap/session\n  accounts: []\n", "at least one account"},
		"bad mail account name":           {mailConfig(strings.Replace(mailAccount, "name: agents", "name: Agents", 1), ""), `name "Agents" does not match`},
		"empty mail account name":         {mailConfig(strings.Replace(mailAccount, "name: agents", `name: ""`, 1), ""), "does not match"},
		"bad mail address":                {mailConfig(strings.Replace(mailAccount, "agents@example.test", "agents", 1), ""), `address "agents" is not a bare email address`},
		"empty mail address":              {mailConfig(strings.Replace(mailAccount, "agents@example.test", `""`, 1), ""), "is not a bare email address"},
		"address with a name":             {mailConfig(strings.Replace(mailAccount, "agents@example.test", `'Agents <agents@example.test>'`, 1), ""), "is not a bare email address"},
		"address in angle brackets":       {mailConfig(strings.Replace(mailAccount, "agents@example.test", `'<agents@example.test>'`, 1), ""), "is not a bare email address"},
		"address with spaces":             {mailConfig(strings.Replace(mailAccount, "agents@example.test", `'  agents@example.test '`, 1), ""), "is not a bare email address"},
		"address with a comment":          {mailConfig(strings.Replace(mailAccount, "agents@example.test", `'agents@example.test (bot)'`, 1), ""), "is not a bare email address"},
		"address with a quoted local":     {mailConfig(strings.Replace(mailAccount, "agents@example.test", `'"a b"@example.test'`, 1), ""), "is not a bare email address"},
		"session_url with user and key":   {"mail:\n  session_url: https://user:secret@post.example/jmap/session\n  accounts:\n" + mailAccount, "without user info"},
		"session_url with user":           {"mail:\n  session_url: https://user@post.example/jmap/session\n  accounts:\n" + mailAccount, "without user info"},
		"session_url with a port only":    {"mail:\n  session_url: https://:8080/jmap/session\n  accounts:\n" + mailAccount, "with a host"},
		"lowercase api_key_env":           {mailConfig(strings.Replace(mailAccount, "MAIL_API_KEY", "mail_api_key", 1), ""), "api_key_env"},
		"leading number api_key_env":      {mailConfig(strings.Replace(mailAccount, "MAIL_API_KEY", "1KEY", 1), ""), "api_key_env"},
		"empty api_key_env":               {mailConfig(strings.Replace(mailAccount, "MAIL_API_KEY", `""`, 1), ""), "api_key_env"},
		"zero masked_quota":               {mailConfig(strings.Replace(mailAccount, "masked_quota: 50", "masked_quota: 0", 1), ""), "masked_quota 0"},
		"missing masked_quota":            {mailConfig(strings.Replace(mailAccount, "      masked_quota: 50\n", "", 1), ""), "masked_quota 0"},
		"huge masked_quota":               {mailConfig(strings.Replace(mailAccount, "masked_quota: 50", "masked_quota: 10001", 1), ""), "masked_quota 10001"},
		"negative masked_quota":           {mailConfig(strings.Replace(mailAccount, "masked_quota: 50", "masked_quota: -1", 1), ""), "masked_quota -1"},
		"duplicate mail account name":     {mailConfig(mailAccount+mailAccountTwo("agents", "other@example.test", "OTHER_KEY"), ""), `account "agents": duplicate name`},
		"duplicate mail address":          {mailConfig(mailAccount+mailAccountTwo("other", "AGENTS@example.test", "OTHER_KEY"), ""), `account "other": duplicate address`},
		"duplicate mail api_key_env":      {mailConfig(mailAccount+mailAccountTwo("other", "other@example.test", "MAIL_API_KEY"), ""), `account "other": duplicate api_key_env`},

		"empty amazon section":           {"amazon: {}\n", "at least one account"},
		"no amazon accounts":             {"amazon:\n  accounts: []\n", "at least one account"},
		"bad amazon account name":        {amazonConfig(strings.Replace(amazonSection, "name: it", "name: IT_1", 1), ""), `name "IT_1" does not match`},
		"empty amazon account name":      {amazonConfig(strings.Replace(amazonSection, "name: it", `name: ""`, 1), ""), "does not match"},
		"duplicate amazon account name":  {amazonConfig(amazonSection+"    - name: it\n      marketplace: IT\n", ""), `account "it": duplicate name`},
		"unverified amazon marketplace":  {amazonConfig(strings.Replace(amazonSection, "marketplace: IT", "marketplace: DE", 1), ""), `account "it": marketplace "DE"`},
		"lowercase amazon marketplace":   {amazonConfig(strings.Replace(amazonSection, "marketplace: IT", "marketplace: it", 1), ""), `account "it": marketplace "it"`},
		"missing amazon marketplace":     {amazonConfig(strings.Replace(amazonSection, "      marketplace: IT\n", "", 1), ""), `account "it": marketplace ""`},
		"shared amazon marketplace":      {amazonConfig(amazonSection+"    - name: it2\n      marketplace: IT\n", ""), `account "it2": marketplace "IT" is already used by account "it"`},
		"unknown amazon key":             {"amazon:\n  host: x\n", "field host not found"},
		"unknown amazon account key":     {amazonConfig(amazonSection+"      cookie: x\n", ""), "field cookie not found"},
		"amazon grant of undefined":      {amazonConfig(amazonSection, "    accounts: [amazon/de]\n"), `account amazon/de: the amazon section defines no account "de"`},
		"amazon grant without a section": {amazonConfig("", "    accounts: [amazon/it]\n"), "account amazon/it: the config has no amazon section"},

		"writes outside the accounts": {client("    accounts: [reddit/a]\n    writes: {reddit/b: [reddit_create_post]}\n"), "writes: account reddit/b is not in accounts"},
		"writes of a bad account":     {client("    writes: {reddit: [reddit_create_post]}\n"), "is not <platform>/<account>"},
		"empty approvals section":     {"approvals: {}\n", "approvals: public_url"},
		"relative public_url":         {approvals("https://reach.example.test", "/reach"), "public_url"},
		"public_url with a query":     {approvals("https://reach.example.test", "https://reach.example.test/?a=1"), "public_url"},
		"ntfy url with a user":        {approvals("https://ntfy.example.test", "https://user:secret@ntfy.example.test"), "ntfy: url"},
		"bad ntfy topic":              {approvals("reach_mcp-1", "a/b"), `topic "a/b"`},
		"bad ntfy token_env":          {approvals("NTFY_TOKEN", "ntfy"), "token_env"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("err = %v, holds the user info of the URL", err)
			}
		})
	}
}

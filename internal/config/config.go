// Package config parses the server config: the Clients, their grants, and
// the throttling limits.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// KnownToolsets lists the Toolsets a grant may name.
var KnownToolsets = []string{"read", "addresses", "dm", "publish"}

type Config struct {
	// Mail is nil when the config has no mail section.
	Mail *Mail `yaml:"mail"`
	// Amazon is nil when the config has no amazon section.
	Amazon *Amazon `yaml:"amazon"`
	// Approvals is nil when the config has no approvals section.
	Approvals *Approvals `yaml:"approvals"`
	Clients   []Client   `yaml:"clients"`
	Limits    Limits     `yaml:"limits"`
}

// Approvals configures how the Owner approves the Write action of a Client
// that cannot ask them: a push with a link back to this server.
type Approvals struct {
	// PublicURL is the address of this server for the Owner's phone.
	PublicURL string `yaml:"public_url"`
	Ntfy      Ntfy   `yaml:"ntfy"`
}

// Ntfy is the topic that gets the push. TokenEnv names the environment
// variable that holds the access token, and is empty for an open topic.
type Ntfy struct {
	URL      string `yaml:"url"`
	Topic    string `yaml:"topic"`
	TokenEnv string `yaml:"token_env"`
}

// Mail configures the mail Platform: one JMAP server and the Accounts that
// reach it with an API key.
type Mail struct {
	SessionURL string        `yaml:"session_url"`
	Accounts   []MailAccount `yaml:"accounts"`
}

// MailAccount is one mail Account. Address names the mailbox that the key
// must belong to. APIKeyEnv names the environment variable that holds the
// key, never the key itself.
type MailAccount struct {
	Name        string `yaml:"name"`
	Address     string `yaml:"address"`
	APIKeyEnv   string `yaml:"api_key_env"`
	MaskedQuota int    `yaml:"masked_quota"`
}

// Amazon configures the Amazon Platform: one anonymous storefront per Account.
type Amazon struct {
	Accounts []AmazonAccount `yaml:"accounts"`
}

// AmazonAccount is one anonymous storefront. Marketplace is a designator from
// AmazonMarketplaces.
type AmazonAccount struct {
	Name        string `yaml:"name"`
	Marketplace string `yaml:"marketplace"`
}

// AmazonMarketplaces lists the storefronts that go-amazon parses cleanly and
// that a live check passed.
var AmazonMarketplaces = []string{"IT"}

type Client struct {
	Name        string       `yaml:"name"`
	TokenSHA256 string       `yaml:"token_sha256"`
	Accounts    []AccountRef `yaml:"accounts"`
	// DefaultAccounts maps a Platform to the Account name used when a call
	// gives no account.
	DefaultAccounts map[string]string `yaml:"default_accounts"`
	Toolsets        []string          `yaml:"toolsets"`
	// Writes names the tools that may act as each Account after an Approval.
	Writes map[AccountRef][]string `yaml:"writes"`
}

// AccountRef is one granted Account, written "<platform>/<account>".
type AccountRef struct {
	Platform string
	Name     string
}

func (a AccountRef) String() string { return a.Platform + "/" + a.Name }

// AnonymousAccount names the Account without a login that YouTube has next to
// the Accounts of the Owner (ADR 0012).
const AnonymousAccount = "anonymous"

// Anonymous reports whether a is such an Account.
func (a AccountRef) Anonymous() bool { return a.Platform == "youtube" && a.Name == AnonymousAccount }

func (a *AccountRef) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	platform, name, ok := strings.Cut(s, "/")
	if !ok || platform == "" || name == "" || strings.Contains(name, "/") || strings.ContainsFunc(name, unicode.IsSpace) {
		return fmt.Errorf("line %d: account %q is not <platform>/<account>", n.Line, s)
	}
	if !knownPlatforms[platform] {
		return fmt.Errorf("line %d: account %q: unknown platform %q", n.Line, s, platform)
	}
	*a = AccountRef{Platform: platform, Name: name}
	return nil
}

type Limits struct {
	RatePerMinute int           `yaml:"rate_per_minute"`
	Burst         int           `yaml:"burst"`
	MaxWait       time.Duration `yaml:"max_wait"`
	CallDeadline  time.Duration `yaml:"call_deadline"`
	BodyCut       int           `yaml:"body_cut"`
}

// DefaultLimits fills each limit the config leaves out.
var DefaultLimits = Limits{
	RatePerMinute: 60,
	Burst:         20,
	MaxWait:       10 * time.Second,
	CallDeadline:  25 * time.Second,
	BodyCut:       4000,
}

// maxMaskedQuota is the largest masked_quota a mail Account may set.
const maxMaskedQuota = 10000

// knownPlatforms lists the Platforms this build has an adapter for.
var knownPlatforms = map[string]bool{"reddit": true, "mail": true, "amazon": true, "linkedin": true, "instagram": true, "youtube": true, "telegram": true, "x": true}

var (
	label     = regexp.MustCompile(`^[a-z0-9-]+$`)
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
	envName   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	ntfyTopic = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// ValidLabel reports whether name can name a Client, or an Account that the
// Owner labels freely.
func ValidLabel(name string) bool { return label.MatchString(name) }

// Parse reads one YAML document and validates it.
func Parse(r io.Reader) (*Config, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("config: empty")
		}
		return nil, fmt.Errorf("config: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("config: holds more than one YAML document")
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	if c.Mail != nil {
		if err := c.Mail.validate(); err != nil {
			return fmt.Errorf("mail: %w", err)
		}
	}
	if c.Amazon != nil {
		if err := c.Amazon.validate(); err != nil {
			return fmt.Errorf("amazon: %w", err)
		}
	}
	if c.Approvals != nil {
		if err := c.Approvals.validate(); err != nil {
			return fmt.Errorf("approvals: %w", err)
		}
	}
	names := map[string]bool{}
	digests := map[string]string{}
	for i, cl := range c.Clients {
		if !ValidLabel(cl.Name) {
			return fmt.Errorf("clients[%d]: name %q does not match [a-z0-9-]+", i, cl.Name)
		}
		if names[cl.Name] {
			return fmt.Errorf("client %q: duplicate name", cl.Name)
		}
		names[cl.Name] = true
		if !sha256Hex.MatchString(cl.TokenSHA256) {
			return fmt.Errorf("client %q: token_sha256 is not 64 lowercase hex digits", cl.Name)
		}
		// Two Clients with one digest would make the bearer verifier pick one at random.
		if other, ok := digests[cl.TokenSHA256]; ok {
			return fmt.Errorf("client %q: token_sha256 is the same as client %q", cl.Name, other)
		}
		digests[cl.TokenSHA256] = cl.Name
		if err := cl.validate(); err != nil {
			return fmt.Errorf("client %q: %w", cl.Name, err)
		}
		if err := c.checkConfiguredGrants(cl); err != nil {
			return fmt.Errorf("client %q: %w", cl.Name, err)
		}
	}
	return c.Limits.applyDefaults()
}

// checkConfiguredGrants refuses a grant on a mail or amazon Account that the
// config does not define. The Accounts of the other Platforms are imported
// later, so their grants have no such check.
func (c *Config) checkConfiguredGrants(cl Client) error {
	for _, a := range cl.Accounts {
		var names []string
		switch {
		case a.Platform == "mail" && c.Mail != nil:
			for _, m := range c.Mail.Accounts {
				names = append(names, m.Name)
			}
		case a.Platform == "amazon" && c.Amazon != nil:
			for _, m := range c.Amazon.Accounts {
				names = append(names, m.Name)
			}
		case a.Platform == "mail" || a.Platform == "amazon":
			return fmt.Errorf("account %s: the config has no %s section", a, a.Platform)
		default:
			continue
		}
		if !slices.Contains(names, a.Name) {
			return fmt.Errorf("account %s: the %s section defines no account %q", a, a.Platform, a.Name)
		}
	}
	return nil
}

func (a Approvals) validate() error {
	if !isBaseURL(a.PublicURL) {
		return errors.New("public_url is not an http or https URL with a host and without user info, query or fragment")
	}
	if !isBaseURL(a.Ntfy.URL) {
		return errors.New("ntfy: url is not an http or https URL with a host and without user info, query or fragment")
	}
	if !ntfyTopic.MatchString(a.Ntfy.Topic) {
		return fmt.Errorf("ntfy: topic %q does not match [A-Za-z0-9_-]{1,64}", a.Ntfy.Topic)
	}
	if a.Ntfy.TokenEnv != "" && !envName.MatchString(a.Ntfy.TokenEnv) {
		return fmt.Errorf("ntfy: token_env %q does not match [A-Z_][A-Z0-9_]*", a.Ntfy.TokenEnv)
	}
	return nil
}

func isBaseURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (a Amazon) validate() error {
	if len(a.Accounts) == 0 {
		return errors.New("accounts: at least one account is required")
	}
	names := map[string]bool{}
	marketplaces := map[string]string{}
	for i, ac := range a.Accounts {
		if !ValidLabel(ac.Name) {
			return fmt.Errorf("accounts[%d]: name %q does not match [a-z0-9-]+", i, ac.Name)
		}
		if names[ac.Name] {
			return fmt.Errorf("account %q: duplicate name", ac.Name)
		}
		names[ac.Name] = true
		if !slices.Contains(AmazonMarketplaces, ac.Marketplace) {
			return fmt.Errorf("account %q: marketplace %q is not a verified storefront (verified: %s)", ac.Name, ac.Marketplace, strings.Join(AmazonMarketplaces, ", "))
		}
		// Two anonymous Accounts on one storefront double the traffic from one IP.
		if other, ok := marketplaces[ac.Marketplace]; ok {
			return fmt.Errorf("account %q: marketplace %q is already used by account %q", ac.Name, ac.Marketplace, other)
		}
		marketplaces[ac.Marketplace] = ac.Name
	}
	return nil
}

func (m Mail) validate() error {
	u, err := url.Parse(m.SessionURL)
	// The message omits the value: a URL with user info holds a secret.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return errors.New("session_url is not an absolute http or https URL with a host and without user info")
	}
	// go-jmap refuses plain http for any other host at the first call.
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return errors.New("session_url: http is allowed for a loopback host only, use https")
	}
	if len(m.Accounts) == 0 {
		return errors.New("accounts: at least one account is required")
	}
	names := map[string]bool{}
	addresses := map[string]bool{}
	envs := map[string]bool{}
	for i, a := range m.Accounts {
		if !ValidLabel(a.Name) {
			return fmt.Errorf("accounts[%d]: name %q does not match [a-z0-9-]+", i, a.Name)
		}
		if names[a.Name] {
			return fmt.Errorf("account %q: duplicate name", a.Name)
		}
		names[a.Name] = true
		parsed, err := mail.ParseAddress(a.Address)
		if err != nil || parsed.Name != "" || parsed.Address != a.Address {
			return fmt.Errorf("account %q: address %q is not a bare email address", a.Name, a.Address)
		}
		// The adapter compares the address with the session username ignoring case.
		lower := strings.ToLower(parsed.Address)
		if addresses[lower] {
			return fmt.Errorf("account %q: duplicate address %q", a.Name, a.Address)
		}
		addresses[lower] = true
		if !envName.MatchString(a.APIKeyEnv) {
			return fmt.Errorf("account %q: api_key_env %q does not match [A-Z_][A-Z0-9_]*", a.Name, a.APIKeyEnv)
		}
		if envs[a.APIKeyEnv] {
			return fmt.Errorf("account %q: duplicate api_key_env %q", a.Name, a.APIKeyEnv)
		}
		envs[a.APIKeyEnv] = true
		if a.MaskedQuota < 1 || a.MaskedQuota > maxMaskedQuota {
			return fmt.Errorf("account %q: masked_quota %d is not between 1 and %d", a.Name, a.MaskedQuota, maxMaskedQuota)
		}
	}
	return nil
}

func (cl Client) validate() error {
	for _, ts := range cl.Toolsets {
		if !slices.Contains(KnownToolsets, ts) {
			return fmt.Errorf("unknown toolset %q (known: %s)", ts, strings.Join(KnownToolsets, ", "))
		}
	}
	perPlatform := map[string]int{}
	for _, a := range cl.Accounts {
		// A call without an account never picks the anonymous one over another.
		if !a.Anonymous() {
			perPlatform[a.Platform]++
		}
	}
	for platform, name := range cl.DefaultAccounts {
		if !slices.Contains(cl.Accounts, AccountRef{Platform: platform, Name: name}) {
			return fmt.Errorf("default account %s/%s is not in accounts", platform, name)
		}
	}
	for a := range cl.Writes {
		if !slices.Contains(cl.Accounts, a) {
			return fmt.Errorf("writes: account %s is not in accounts", a)
		}
	}
	for platform, n := range perPlatform {
		if _, ok := cl.DefaultAccounts[platform]; n > 1 && !ok {
			return fmt.Errorf("%d accounts on platform %q need a default_accounts entry", n, platform)
		}
	}
	return nil
}

func (l *Limits) applyDefaults() error {
	if l.RatePerMinute < 0 || l.Burst < 0 || l.MaxWait < 0 || l.CallDeadline < 0 || l.BodyCut < 0 {
		return errors.New("limits: values must not be negative")
	}
	d := DefaultLimits
	l.RatePerMinute = cmp.Or(l.RatePerMinute, d.RatePerMinute)
	l.Burst = cmp.Or(l.Burst, d.Burst)
	l.MaxWait = cmp.Or(l.MaxWait, d.MaxWait)
	l.CallDeadline = cmp.Or(l.CallDeadline, d.CallDeadline)
	l.BodyCut = cmp.Or(l.BodyCut, d.BodyCut)
	return nil
}

func isLoopback(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

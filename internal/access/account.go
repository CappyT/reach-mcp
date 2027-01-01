package access

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// ErrOutsideGrant prefixes every refusal of a call that the Client's grant
// does not cover.
var ErrOutsideGrant = errors.New("outside_grant")

// Grant is what one Client may use: its Toolsets and its Accounts per
// Platform.
type Grant struct {
	Client   string
	toolsets map[string]bool
	accounts map[string][]string
	defaults map[string]string
	writes   map[config.AccountRef][]string
}

// NewGrant builds the grant of a Client that config.Parse validated.
func NewGrant(c config.Client) *Grant {
	g := &Grant{
		Client:   c.Name,
		toolsets: map[string]bool{},
		accounts: map[string][]string{},
		defaults: c.DefaultAccounts,
		writes:   c.Writes,
	}
	for _, ts := range c.Toolsets {
		g.toolsets[ts] = true
	}
	for _, a := range c.Accounts {
		g.accounts[a.Platform] = append(g.accounts[a.Platform], a.Name)
	}
	return g
}

// AccountFor returns the Account that a call to t runs as. A Public tool needs
// any Account on the Platform and runs as the anonymous one.
func (g *Grant) AccountFor(t Tool, requested string) (string, error) {
	if t.Public && len(g.accounts[t.Platform]) > 0 {
		return config.AnonymousAccount, nil
	}
	return g.ResolveAccount(t.Platform, requested)
}

// ResolveAccount returns the Account a call on platform runs as: requested
// when given, else the Client's default Account, else its only Account there.
// An anonymous Account does not count next to an Account of the Owner.
func (g *Grant) ResolveAccount(platform, requested string) (string, error) {
	names := g.accounts[platform]
	if requested != "" {
		if !slices.Contains(names, requested) {
			return "", fmt.Errorf("%w: account %s/%s", ErrOutsideGrant, platform, requested)
		}
		return requested, nil
	}
	if d, ok := g.defaults[platform]; ok {
		return d, nil
	}
	if owned := slices.DeleteFunc(slices.Clone(names), func(name string) bool {
		return config.AccountRef{Platform: platform, Name: name}.Anonymous()
	}); len(owned) > 0 {
		names = owned
	}
	if len(names) == 1 {
		return names[0], nil
	}
	if len(names) > 1 {
		return "", tools.Invalid(fmt.Sprintf("account is required on platform %s: one of %s", platform, strings.Join(names, ", ")))
	}
	return "", fmt.Errorf("%w: no account on platform %s", ErrOutsideGrant, platform)
}

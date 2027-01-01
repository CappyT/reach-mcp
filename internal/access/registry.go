package access

import (
	"fmt"
	"slices"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// Tool describes where a tool belongs: the Platform it calls and the Toolset
// that grants it. Write is true for a Write action and false for a Read action.
// NeedsApproval is true for a Write action that also needs a writes entry of
// the Account and an Approval of the Owner. Public is true for a tool that runs
// as the anonymous Account of its Platform, whatever Account the Client has.
type Tool struct {
	Name          string
	Platform      string
	Toolset       string
	Write         bool
	NeedsApproval bool
	Public        bool
}

// Registry maps every tool name of the server to its Tool, whatever the
// Client.
type Registry struct {
	tools map[string]Tool
}

func NewRegistry(tools ...Tool) (*Registry, error) {
	r := &Registry{tools: make(map[string]Tool, len(tools))}
	for _, t := range tools {
		if _, dup := r.tools[t.Name]; dup {
			return nil, fmt.Errorf("tool %q registered twice", t.Name)
		}
		r.tools[t.Name] = t
	}
	return r, nil
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// AllowsToolset reports whether the grant holds the Toolset.
func (g *Grant) AllowsToolset(toolset string) bool {
	return g.toolsets[toolset]
}

// AllowsTool reports whether the Client sees the tool: its Toolset is granted
// and the Client has at least one Account on its Platform that may use it.
func (g *Grant) AllowsTool(t Tool) bool {
	return g.AllowsToolset(t.Toolset) && slices.ContainsFunc(g.accounts[t.Platform], func(account string) bool {
		return g.CheckAccount(t, account) == nil
	})
}

// CheckAccount refuses a tool that is not Public on an anonymous Account, and a
// tool that needs an Approval on an Account whose writes entry does not name it.
// It accepts every other tool.
func (g *Grant) CheckAccount(t Tool, account string) error {
	ref := config.AccountRef{Platform: t.Platform, Name: account}
	if ref.Anonymous() && !t.Public {
		return tools.Invalid(fmt.Sprintf("%s needs an Account of the Owner, and %s has no login", t.Name, ref))
	}
	if !t.NeedsApproval || slices.Contains(g.writes[ref], t.Name) {
		return nil
	}
	return fmt.Errorf("%w: the config does not enable %s for account %s", ErrOutsideGrant, t.Name, ref)
}

// OutsideToolset is the refusal for a call to a tool whose Toolset the Client
// lacks.
func OutsideToolset(t Tool) error {
	return fmt.Errorf("%w: tool %s needs Toolset %s", ErrOutsideGrant, t.Name, t.Toolset)
}

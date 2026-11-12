package access

import "fmt"

// Tool describes where a tool belongs: the Platform it calls and the Toolset
// that grants it. Write is true for a Write action and false for a Read action.
type Tool struct {
	Name     string
	Platform string
	Toolset  string
	Write    bool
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
// and the Client has at least one Account on its Platform.
func (g *Grant) AllowsTool(t Tool) bool {
	return g.AllowsToolset(t.Toolset) && len(g.accounts[t.Platform]) > 0
}

// OutsideToolset is the refusal for a call to a tool whose Toolset the Client
// lacks.
func OutsideToolset(t Tool) error {
	return fmt.Errorf("%w: tool %s needs Toolset %s", ErrOutsideGrant, t.Name, t.Toolset)
}

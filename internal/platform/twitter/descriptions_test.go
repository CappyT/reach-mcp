package twitter

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
)

// allTools lists every tool as a Client sees it that may write everything.
func allTools(t *testing.T, h *harness) []*mcp.Tool {
	t.Helper()
	s, err := server.NewLocalServer([]config.AccountRef{{Platform: platform, Name: testAccount}}, h.a.Tools(), true, nil)
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Tools
}

func TestDescriptions(t *testing.T) {
	h := newUnconnected(t)
	infos := map[string]access.Tool{}
	for _, tool := range h.a.Tools() {
		infos[tool.Tool.Name] = tool.Tool
	}
	listed := allTools(t, h)
	if len(listed) != len(infos) {
		t.Errorf("listed %d tools, want %d", len(listed), len(infos))
	}
	destructive := []string{"x_delete_post", "x_update_profile"}
	for _, tool := range listed {
		write := infos[tool.Name].Write
		stats := strings.HasSuffix(tool.Name, "_stats")
		if noted := strings.HasSuffix(tool.Description, untrustedNote); noted == (write || stats) {
			t.Errorf("%s: note about the text of users = %v", tool.Name, noted)
		}
		if n := len(strings.TrimSuffix(tool.Description, untrustedNote)); n > 220 {
			t.Errorf("the description of %s has %d characters: %q", tool.Name, n, tool.Description)
		}
		ann := tool.Annotations
		if ann == nil || ann.ReadOnlyHint == write || !write && tool.OutputSchema == nil {
			t.Errorf("%s: annotations %+v, output schema %v", tool.Name, ann, tool.OutputSchema != nil)
		}
		if write && *ann.DestructiveHint != slices.Contains(destructive, tool.Name) {
			t.Errorf("%s: destructive = %v", tool.Name, *ann.DestructiveHint)
		}
	}
}

func TestArgumentsWithAFixedSet(t *testing.T) {
	h := newUnconnected(t)
	enums := map[string]int{}
	for _, tool := range allTools(t, h) {
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatalf("%s: input schema is a %T", tool.Name, tool.InputSchema)
		}
		props, _ := schema["properties"].(map[string]any)
		if props["account"] == nil {
			t.Errorf("%s takes no account", tool.Name)
		}
		for name, p := range props {
			if values, ok := p.(map[string]any)["enum"].([]any); ok {
				enums[tool.Name+" "+name] = len(values)
			}
		}
	}
	for arg, n := range map[string]int{
		userPostsTool + " filter": 3, repliesTool + " sort": 3, feedTool + " source": 3, searchTool + " type": 3,
		notificationsTool + " filter": 2, "x_get_account_stats days": 5,
	} {
		if enums[arg] != n {
			t.Errorf("enum of %s has %d values, want %d", arg, enums[arg], n)
		}
	}
}

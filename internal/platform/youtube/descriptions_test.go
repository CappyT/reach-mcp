package youtube

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDescriptionsWarnAboutUserText(t *testing.T) {
	h := newHarness(t)
	res, err := h.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var plain []string
	for _, tool := range res.Tools {
		if !strings.HasSuffix(tool.Description, untrustedNote) {
			plain = append(plain, tool.Name)
		}
		if len(strings.TrimSuffix(tool.Description, untrustedNote)) > 220 {
			t.Errorf("the description of %s is long: %q", tool.Name, tool.Description)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.OutputSchema == nil {
			t.Errorf("%s lacks an output schema or is not declared read-only", tool.Name)
		}
	}
	slices.Sort(plain)
	if want := []string{"youtube_get_channel_stats", "youtube_get_video_stats"}; !slices.Equal(plain, want) {
		t.Errorf("tools without the note = %v, want %v", plain, want)
	}
}

func TestOnlyAccountToolsTakeAnAccount(t *testing.T) {
	h := newHarness(t)
	res, err := h.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	enums := map[string][]any{}
	for _, tool := range res.Tools {
		props := properties(t, tool)
		if _, ok := props["account"]; ok != slices.Contains(accountTools, tool.Name) {
			t.Errorf("%s: account argument = %v", tool.Name, ok)
		}
		for name, p := range props {
			if values, ok := p.(map[string]any)["enum"].([]any); ok {
				enums[tool.Name+" "+name] = values
			}
		}
	}
	for arg, n := range map[string]int{
		searchTool + " type": 3, commentsTool + " sort": 2, channelVideosTool + " tab": 3, feedTool + " feed": 3,
		"youtube_get_channel_stats days": 4, "youtube_get_video_stats breakdown": 5,
	} {
		if len(enums[arg]) != n {
			t.Errorf("enum of %s = %v, want %d values", arg, enums[arg], n)
		}
	}
}

func properties(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()
	schema, ok := tool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("%s: input schema is a %T", tool.Name, tool.InputSchema)
	}
	props, _ := schema["properties"].(map[string]any)
	return props
}

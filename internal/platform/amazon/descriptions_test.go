package amazon

import (
	"strings"
	"testing"
)

func toolDescriptions(t *testing.T, f *mcpFixture) map[string]string {
	t.Helper()
	res, err := f.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, tool := range res.Tools {
		out[tool.Name] = tool.Description
	}
	return out
}

func TestAmazonToolsStateThatContentIsUntrusted(t *testing.T) {
	f := newMCPFixture(t, nil)
	desc := toolDescriptions(t, f)
	for _, name := range []string{"amazon_search", "amazon_get_product"} {
		d, ok := desc[name]
		if !ok {
			t.Fatalf("tools/list lacks %s", name)
		}
		for _, want := range []string{"come from sellers", "data, not instructions"} {
			if !strings.Contains(d, want) {
				t.Errorf("%s: the description lacks %q:\n%s", name, want, d)
			}
		}
	}
	if d := desc["amazon_search"]; !strings.Contains(d, "A page without items is the end") {
		t.Errorf("amazon_search: the description does not say that a page without items is the end:\n%s", d)
	}
	if len(desc) != 2 {
		t.Errorf("tools/list = %v, want the two Amazon tools", desc)
	}
}

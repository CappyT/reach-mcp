package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// linkedinTools are the LinkedIn tools of the read Toolset.
var linkedinTools = []string{
	"linkedin_get_comments",
	"linkedin_get_content_stats",
	"linkedin_get_feed",
	"linkedin_get_member_posts",
	"linkedin_get_notifications",
	"linkedin_get_post",
	"linkedin_get_post_stats",
	"linkedin_get_profile",
	"linkedin_search",
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestServeWithLinkedIn(t *testing.T) {
	answers := map[string]string{"identityDashProfilesByMe": "me.json", "identityDashProfilesByMemberIdentity": "profile.json"}
	h := startServeWith(t, serveSetup{
		accounts: "[linkedin/jane-doe]",
		linkedin: roundTrip(func(r *http.Request) (*http.Response, error) {
			f, err := os.Open(filepath.Join("..", "..", "internal", "platform", "linkedin", "testdata", answers[r.URL.Query().Get("queryName")]))
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: f, Request: r}, err
		}),
	})
	cs := h.connect(t)
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.OutputSchema == nil || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s lacks an output schema or is not declared read-only", tool.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, linkedinTools) {
		t.Errorf("tools/list = %v, want %v", names, linkedinTools)
	}

	var out strings.Builder
	o := accountImportOptions{Platform: "linkedin", Account: "jane-doe", AdminSocket: h.socket}
	if err := runAccountImport(t.Context(), o, strings.NewReader("fake-li-at-value\n"), &out); err != nil {
		t.Fatalf("account import: %v", err)
	}
	if strings.TrimSpace(out.String()) != "jane-doe" {
		t.Errorf("account import prints %q", out.String())
	}
	call, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "linkedin_get_profile"})
	if err != nil {
		t.Fatal(err)
	}
	if text := call.Content[0].(*mcp.TextContent).Text; call.IsError || !strings.Contains(text, `"public_id":"fake-member-6"`) {
		t.Errorf("linkedin_get_profile = %s", text)
	}

	o.Account = "Jane Doe T"
	if err := runAccountImport(t.Context(), o, strings.NewReader("fake-li-at-value"), io.Discard); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("import under a bad label = %v, want HTTP 400", err)
	}
	if strings.Contains(h.logs.String(), "fake-li-at-value") {
		t.Error("the logs hold the cookie")
	}
}

func TestServeWithoutALinkedInGrantListsNoLinkedInTool(t *testing.T) {
	res, err := startServe(t).connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "linkedin_") {
			t.Errorf("tools/list holds %s", tool.Name)
		}
	}
}

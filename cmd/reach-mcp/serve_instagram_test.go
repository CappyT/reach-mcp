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

// instagramTools are the Instagram tools of the read Toolset.
var instagramTools = []string{
	"instagram_get_account_stats",
	"instagram_get_audience_stats",
	"instagram_get_comments",
	"instagram_get_notifications",
	"instagram_get_post",
	"instagram_get_post_stats",
	"instagram_get_profile",
	"instagram_get_user_posts",
	"instagram_search",
}

func TestServeWithInstagram(t *testing.T) {
	answers := map[string]string{"/api/v1/accounts/current_user/": "current_user.json", "/api/v1/users/9001/info/": "profile.json"}
	h := startServeWith(t, serveSetup{
		accounts: "[instagram/brand]",
		instagram: roundTrip(func(r *http.Request) (*http.Response, error) {
			f, err := os.Open(filepath.Join("..", "..", "internal", "platform", "instagram", "testdata", answers[r.URL.Path]))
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
	if !slices.Equal(names, instagramTools) {
		t.Errorf("tools/list = %v, want %v", names, instagramTools)
	}

	const line = "sessionid=9001%3Afakesessionvalue; csrftoken=fakecsrftokenvalue"
	var out strings.Builder
	o := accountImportOptions{Platform: "instagram", Account: "brand", AdminSocket: h.socket}
	if err := runAccountImport(t.Context(), o, strings.NewReader("Cookie: "+line+"\n"), &out); err != nil {
		t.Fatalf("account import: %v", err)
	}
	if strings.TrimSpace(out.String()) != "brand" {
		t.Errorf("account import prints %q", out.String())
	}
	call, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "instagram_get_profile"})
	if err != nil {
		t.Fatal(err)
	}
	if text := call.Content[0].(*mcp.TextContent).Text; call.IsError || !strings.Contains(text, `"username":"example.studio"`) {
		t.Errorf("instagram_get_profile = %s", text)
	}

	if err := runAccountImport(t.Context(), o, strings.NewReader("sessionid=9001%3Afakesessionvalue"), io.Discard); err == nil || !strings.Contains(err.Error(), "csrftoken (HTTP 400)") {
		t.Errorf("import without csrftoken = %v, want HTTP 400", err)
	}
	if logs := h.logs.String(); strings.Contains(logs, "fakesessionvalue") || strings.Contains(logs, "fakecsrftokenvalue") {
		t.Error("the logs hold a cookie")
	}
}

func TestServeWithoutAnInstagramGrantListsNoInstagramTool(t *testing.T) {
	res, err := startServe(t).connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if strings.HasPrefix(tool.Name, "instagram_") {
			t.Errorf("tools/list holds %s", tool.Name)
		}
	}
}

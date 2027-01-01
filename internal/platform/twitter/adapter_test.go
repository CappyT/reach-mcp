package twitter

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
)

var (
	readTools = []string{
		"x_get_account_stats", feedTool, notificationsTool, "x_get_post", "x_get_post_stats", "x_get_profile", repliesTool, userPostsTool, searchTool,
	}
	dmTools      = []string{messagesTool, conversationsTool, "x_send_message"}
	publishTools = []string{"x_create_post", "x_delete_post", "x_repost", "x_update_profile"}
)

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tool := range res.Tools {
		out = append(out, tool.Name)
	}
	slices.Sort(out)
	return out
}

func TestToolsetOfEachTool(t *testing.T) {
	h := newHarness(t)
	got := map[string][]string{}
	for _, tool := range h.a.Tools() {
		if tool.Tool.Platform != "x" || !strings.HasPrefix(tool.Tool.Name, "x_") {
			t.Errorf("tool %s of platform %s", tool.Tool.Name, tool.Tool.Platform)
		}
		write := tool.Tool.Toolset == toolsetPublish || tool.Tool.Name == "x_send_message"
		if tool.Tool.Write != write || tool.Tool.NeedsApproval != write {
			t.Errorf("%s: write %v, needs an Approval %v", tool.Tool.Name, tool.Tool.Write, tool.Tool.NeedsApproval)
		}
		got[tool.Tool.Toolset] = append(got[tool.Tool.Toolset], tool.Tool.Name)
	}
	for toolset, want := range map[string][]string{toolsetRead: readTools, toolsetDM: dmTools, toolsetPublish: publishTools} {
		if names := slices.Sorted(slices.Values(got[toolset])); !slices.Equal(names, slices.Sorted(slices.Values(want))) {
			t.Errorf("toolset %s = %v, want %v", toolset, names, want)
		}
	}
}

// The grant of these Clients has no writes, so a Write tool stays hidden.
func TestToolsOfAGrant(t *testing.T) {
	h := newHarness(t)
	dmReads := []string{messagesTool, conversationsTool}
	for name, tc := range map[string]struct{ toolsets, want []string }{
		"read":    {[]string{toolsetRead}, readTools},
		"dm":      {[]string{toolsetDM}, dmReads},
		"both":    {[]string{toolsetRead, toolsetDM}, slices.Concat(readTools, dmReads)},
		"publish": {[]string{toolsetPublish}, nil},
	} {
		if got := toolNames(t, h.connect(t, tc.toolsets...)); !slices.Equal(got, slices.Sorted(slices.Values(tc.want))) {
			t.Errorf("%s: tools = %v, want %v", name, got, tc.want)
		}
	}
}

func TestPageTokenOfAnotherToolOrQueryIsRefused(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	page := twittertest.Timeline("page-2", twittertest.PostEntry(bobPost))
	h.fake.On(pSearch, twittertest.Data(dataSearch, page))
	h.fake.On(pForYou, twittertest.Data(dataHome, page))
	h.fake.On(pUserPosts, twittertest.Data(dataUserPosts, page))
	first := func(tool string, args map[string]any) string {
		t.Helper()
		var page struct {
			NextPageToken string `json:"next_page_token"`
		}
		h.result(t, tool, args, &page)
		if page.NextPageToken == "" {
			t.Fatalf("%s gives no page token", tool)
		}
		return page.NextPageToken
	}
	search := first(searchTool, map[string]any{"query": "steam"})
	feed := first(feedTool, nil)
	posts := first(userPostsTool, map[string]any{"user": "bob"})
	h.result(t, searchTool, map[string]any{"query": "steam", "page_token": search}, new(searchOut))
	if got := h.last().Variables["cursor"]; got != "page-2" {
		t.Errorf("cursor = %v", got)
	}
	// The handle of a user has no case.
	h.result(t, userPostsTool, map[string]any{"user": "https://x.com/Bob", "page_token": posts}, new(postsOut))
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"another search text":     {searchTool, map[string]any{"query": "boiler", "page_token": search}},
		"another search type":     {searchTool, map[string]any{"query": "steam", "type": typeLatest, "page_token": search}},
		"another feed":            {feedTool, map[string]any{"source": sourceBookmarks, "page_token": feed}},
		"another user":            {userPostsTool, map[string]any{"user": "carl", "page_token": posts}},
		"another filter":          {userPostsTool, map[string]any{"user": "bob", "filter": filterReplies, "page_token": posts}},
		"a token of another tool": {notificationsTool, map[string]any{"page_token": feed}},
		"a text that is no token": {searchTool, map[string]any{"query": "steam", "page_token": "fake"}},
	} {
		t.Run(name, func(t *testing.T) { h.refusedUnsent(t, tc.tool, tc.args) })
	}
}

func TestBadArgumentsSendNothing(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"user":            {"x_get_profile", map[string]any{"user": "not a handle"}},
		"user of posts":   {userPostsTool, map[string]any{"user": "https://example.com/bob"}},
		"post":            {"x_get_post", map[string]any{"post": "https://example.com/bob/status/1"}},
		"post of replies": {repliesTool, map[string]any{"post": "bob"}},
		"post of stats":   {"x_get_post_stats", map[string]any{"post": "bob"}},
		"query":           {searchTool, map[string]any{"query": " "}},
		"chat":            {messagesTool, map[string]any{"conversation_id": "../1"}},
	} {
		t.Run(name, func(t *testing.T) { h.refusedUnsent(t, tc.tool, tc.args) })
	}
}

func TestCallsAreLoggedAtDebug(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pSearch, tooMany)
	h.callTool(t, searchTool, map[string]any{"query": "secret-query"})
	if want := `"msg":"x call","account":"brand","op":"timelines.SearchPosts","ok":false,"status":429,"rate_limited":true`; !strings.Contains(h.logs.String(), want) {
		t.Errorf("no line with %s:\n%s", want, h.logs)
	}
	if strings.Contains(h.logs.String(), "secret-query") {
		t.Error("the logs hold the query")
	}
}

package youtube

import (
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
)

var (
	publicTools = []string{
		"youtube_get_channel", channelVideosTool, commentsTool, playlistTool, transcriptTool, "youtube_get_video", searchTool,
	}
	accountTools = []string{
		"youtube_get_channel_stats", feedTool, notificationsTool, "youtube_get_video_stats", playlistsTool, subscriptionsTool,
	}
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

func TestToolsOfAGrant(t *testing.T) {
	h := newHarness(t)
	all := slices.Sorted(slices.Values(slices.Concat(publicTools, accountTools)))
	for name, tc := range map[string]struct {
		accounts, want []string
	}{
		"anonymous": {[]string{config.AnonymousAccount}, publicTools},
		"owner":     {[]string{testAccount}, all},
		"both":      {[]string{config.AnonymousAccount, testAccount}, all},
		"none":      {nil, nil},
	} {
		if got := toolNames(t, h.connect(t, tc.accounts...)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: tools = %v, want %v", name, got, tc.want)
		}
	}
}

func TestPublicToolsNeverSendACookie(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.answerPublicReads(t)
	h.cs = h.connect(t, testAccount)
	before := len(h.fake.sent())
	for name, args := range map[string]map[string]any{
		"youtube_get_channel": {"channel": otherChannel},
		channelVideosTool:     {"channel": otherChannel},
		commentsTool:          {"video": testVideo},
		playlistTool:          {"playlist": "PLtest"},
		transcriptTool:        {"video": testVideo},
		"youtube_get_video":   {"video": testVideo},
		searchTool:            {"query": "steam"},
	} {
		h.result(t, name, args, new(map[string]any))
	}
	sent := h.fake.sent()[before:]
	if len(sent) < len(publicTools) {
		t.Fatalf("sent %d requests", len(sent))
	}
	for _, r := range sent {
		if r.cookie != "" {
			t.Errorf("%s sends a cookie of the Owner", r.op)
		}
	}
}

func TestAccountToolRefusesTheAnonymousAccount(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for _, name := range accountTools {
		args := map[string]any{"account": config.AnonymousAccount}
		if name == "youtube_get_video_stats" {
			args["video"] = testVideo
		}
		if n := h.sentBy(func() {
			h.toolError(t, name, args, "invalid_argument: "+name+" needs an Account of the Owner, and youtube/anonymous has no login")
		}); n != 0 {
			t.Errorf("%s sent %d requests", name, n)
		}
	}
}

func TestPageTokenOfAnotherToolOrQueryIsRefused(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	if _, err := h.s.ImportAccount(t.Context(), otherAccount, newLine); err != nil {
		t.Fatal(err)
	}
	h.cs = h.connect(t, config.AnonymousAccount, testAccount, otherAccount)
	h.fake.on(pSearch, list(videoItem))
	h.fake.on(pHistory, list(videoItem))
	h.fake.on(pNext, commentSection(comment{id: "c1", text: "Nice"}))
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
	comments := first(commentsTool, map[string]any{"video": testVideo})
	history := first(feedTool, map[string]any{"feed": feedHistory, "account": testAccount})
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"another search text":       {searchTool, map[string]any{"query": "boiler", "page_token": search}},
		"another search type":       {searchTool, map[string]any{"query": "steam", "type": typeChannels, "page_token": search}},
		"comments of another video": {commentsTool, map[string]any{"video": listedVideo, "page_token": comments}},
		"another comment order":     {commentsTool, map[string]any{"video": testVideo, "sort": sortNewest, "page_token": comments}},
		"another feed":              {feedTool, map[string]any{"feed": feedHome, "account": testAccount, "page_token": history}},
		"another account":           {feedTool, map[string]any{"feed": feedHistory, "account": otherAccount, "page_token": history}},
		"a token of another tool":   {playlistTool, map[string]any{"playlist": "PLtest", "page_token": search}},
		"a text that is no token":   {searchTool, map[string]any{"query": "steam", "page_token": "fake"}},
	} {
		t.Run(name, func(t *testing.T) { h.refusedUnsent(t, tc.tool, tc.args) })
	}
}

func TestCallsAreLoggedAtDebug(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pHistory, tooMany)
	h.fake.on(pSearch, list(videoItem))
	h.callTool(t, feedTool, map[string]any{"feed": feedHistory})
	h.callTool(t, searchTool, map[string]any{"query": "secret-query"})
	for _, want := range []string{
		`"msg":"youtube call","account":"brand","op":"History","ok":false,"status":429,"rate_limited":true`,
		`"msg":"youtube call","account":"anonymous","op":"SearchVideos","ok":true,"status":0,"rate_limited":false`,
	} {
		if !strings.Contains(h.logs.String(), want) {
			t.Errorf("no line with %s:\n%s", want, h.logs)
		}
	}
	if strings.Contains(h.logs.String(), "secret-query") {
		t.Error("the logs hold the query")
	}
}

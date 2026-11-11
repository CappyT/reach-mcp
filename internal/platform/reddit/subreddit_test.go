package reddit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func testdataResponse(t *testing.T, name string) reddittest.Response {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return reddittest.Response{Body: string(b)}
}

func profileHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).subredditTool, (*Adapter).userTool)
	h.importJDoe42(t)
	return h
}

func TestSubredditResult(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, "subreddit/golang.json"))
	h.fake.SetOperation("GetSubredditRules", testdataResponse(t, "subreddit/golang_rules.json"))

	var got SubredditResult
	h.result(t, "reddit_get_subreddit", map[string]any{"name": "r/golang"}, &got)

	want := Community{
		Name:        "golang",
		Title:       "The Go Programming Language",
		Description: "Ask questions and post articles about the Go programming language.",
		Subscribers: 300123,
		CreatedAt:   "2009-11-10T20:22:38Z",
	}
	if got.Community != want {
		t.Errorf("community = %+v, want %+v", got.Community, want)
	}
	if len(got.Rules) != 2 || got.Rules[0] != (Rule{Title: "Be friendly and welcoming.", Description: "<p>Be kind.</p>"}) || got.Rules[1] != (Rule{Title: "Be patient."}) {
		t.Errorf("rules = %+v", got.Rules)
	}
	if n := h.fake.Calls("SubredditInfoByName") + h.fake.Calls("GetSubredditRules"); n != 2 {
		t.Errorf("%d operations, want 2 (one throttle token each)", n)
	}
}

func TestSubredditNotFound(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, "subreddit/not_found.json"))
	text := h.toolError(t, "reddit_get_subreddit", map[string]any{"name": "nosuchplace"}, tools.CodeNotFound)
	if !strings.Contains(text, "nosuchplace") {
		t.Errorf("text %q does not name the subreddit", text)
	}
	if n := h.fake.Calls("GetSubredditRules"); n != 0 {
		t.Errorf("rules fetched %d times for a missing subreddit", n)
	}
}

func TestSubredditUnavailable(t *testing.T) {
	for _, tc := range []struct{ name, info, reason, want string }{
		{"private", "subreddit/private.json", "subreddit/private_reason.json", "PRIVATE"},
		{"banned", "subreddit/banned.json", "subreddit/banned_reason.json", "BANNED"},
		{"reason missing falls back to typename", "subreddit/banned.json", "subreddit/not_found.json", "UnavailableSubreddit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := profileHarness(t)
			h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, tc.info))
			h.fake.SetOperation("GetUnavailableSubredditReason", testdataResponse(t, tc.reason))
			text := h.toolError(t, "reddit_get_subreddit", map[string]any{"name": "closed"}, tools.CodeUnavailable)
			if !strings.Contains(text, tc.want) || !strings.Contains(text, `"closed"`) {
				t.Errorf("text %q lacks the reason %s or the name", text, tc.want)
			}
		})
	}
}

func TestSubredditNSFW(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, "subreddit/nsfw.json"))
	h.fake.SetOperation("GetSubredditRules", testdataResponse(t, "subreddit/golang_rules.json"))

	h.toolError(t, "reddit_get_subreddit", map[string]any{"name": "adultplace"}, tools.CodeNotFound)
	if n := h.fake.Calls("GetSubredditRules"); n != 0 {
		t.Errorf("rules fetched %d times for a hidden subreddit", n)
	}

	var got SubredditResult
	h.result(t, "reddit_get_subreddit", map[string]any{"name": "adultplace", "include_nsfw": true}, &got)
	if got.Name != "adultplace" || !got.NSFW {
		t.Errorf("result = %+v", got)
	}
}

package reddit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	subredditOp = "SubredditFeedSdui"
	hydrateOp   = "PostsByIds"
	upvotedOp   = "UpvotedPosts"
	feedTool    = "reddit_get_feed"
)

func feedFixture(t *testing.T, name string) reddittest.Response {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "feed", name))
	if err != nil {
		t.Fatal(err)
	}
	return reddittest.Response{Body: string(b)}
}

func newFeedHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).feedTool)
	h.importJDoe42(t)
	return h
}

func postIDs(out feedOut) []string {
	ids := []string{}
	for _, p := range out.Posts {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestFeedItemFieldsAndBodyCut(t *testing.T) {
	h := newFeedHarness(t)
	h.a.limits.BodyCut = 10
	h.fake.SetOperation(subredditOp, feedFixture(t, "page.json"))
	h.fake.SetOperation(hydrateOp, feedFixture(t, "hydrate_page.json"))

	var out feedOut
	h.result(t, feedTool, map[string]any{"source": "subreddit", "name": "golang", "sort": "new"}, &out)

	if got := postIDs(out); strings.Join(got, ",") != "t3_a1,t3_a2" {
		t.Fatalf("ids = %v, want t3_a1 and t3_a2 (the NSFW item dropped)", got)
	}
	want := Post{
		ID: "t3_a1", Title: "First post", Author: "alice", Subreddit: "golang",
		CreatedAt: "2026-09-07T19:01:38Z", Score: 10, NumComments: 3,
		Permalink: "/r/golang/comments/a1/", URL: "https://example.com/t3_a1",
		Body: "0123456789", BodyTruncated: true,
	}
	if out.Posts[0] != want {
		t.Errorf("first post = %+v\nwant %+v", out.Posts[0], want)
	}
	if p := out.Posts[1]; p.Body != "short body" || p.BodyTruncated {
		t.Errorf("a body of exactly the cut length = %q, truncated %v", p.Body, p.BodyTruncated)
	}
	if out.NextPageToken == "" {
		t.Error("no page token for a page with a next page")
	}
	if got := h.fake.Calls(hydrateOp); got != 1 {
		t.Errorf("hydration calls = %d, want 1", got)
	}
}

func TestFeedPageTokenRoundTrip(t *testing.T) {
	h := newFeedHarness(t)
	h.fake.QueueOperation(subredditOp, feedFixture(t, "page.json"))
	h.fake.QueueOperation(hydrateOp, feedFixture(t, "hydrate_page.json"))
	h.fake.QueueOperation(subredditOp, feedFixture(t, "page_last.json"))
	h.fake.QueueOperation(hydrateOp, feedFixture(t, "hydrate_last.json"))
	args := map[string]any{"source": "subreddit", "name": "golang"}

	var first feedOut
	h.result(t, feedTool, args, &first)
	args["page_token"] = first.NextPageToken
	var second feedOut
	h.result(t, feedTool, args, &second)

	if got := strings.Join(postIDs(second), ","); got != "t3_a3" {
		t.Errorf("second page = %s, want t3_a3 and no item of the first page", got)
	}
	if second.NextPageToken != "" {
		t.Errorf("last page has token %q", second.NextPageToken)
	}
	if got := h.fake.Calls(subredditOp); got != 2 {
		t.Errorf("feed calls = %d, want 2", got)
	}
}

func TestFeedNSFWItemIsDroppedAndTheTokenStays(t *testing.T) {
	cases := []struct {
		name, hydration string
	}{
		{"flagged by hydration", "hydrate_nsfw_returned.json"},
		{"dropped by hydration, flagged by the card", "hydrate_page.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newFeedHarness(t)
			h.fake.SetOperation(subredditOp, feedFixture(t, "page.json"))
			h.fake.SetOperation(hydrateOp, feedFixture(t, tc.hydration))
			args := map[string]any{"source": "subreddit", "name": "golang"}

			var out feedOut
			h.result(t, feedTool, args, &out)
			if got := strings.Join(postIDs(out), ","); got != "t3_a1,t3_a2" {
				t.Errorf("default ids = %s, want t3_a1,t3_a2", got)
			}
			if out.NextPageToken == "" {
				t.Error("the page token was lost with the dropped item")
			}

			args["include_nsfw"] = true
			out = feedOut{}
			h.result(t, feedTool, args, &out)
			if got := strings.Join(postIDs(out), ","); got != "t3_a1,t3_n1,t3_a2" {
				t.Fatalf("include_nsfw ids = %s, want t3_a1,t3_n1,t3_a2", got)
			}
			if !out.Posts[1].NSFW {
				t.Error("the NSFW item is not flagged")
			}
			if out.Posts[1].Permalink == "" {
				t.Error("an item has no permalink")
			}
		})
	}
}

func TestFeedUpvotedSkipsHydration(t *testing.T) {
	h := newFeedHarness(t)
	h.fake.SetOperation(upvotedOp, feedFixture(t, "upvoted.json"))

	var out feedOut
	h.result(t, feedTool, map[string]any{"source": "upvoted"}, &out)

	if got := strings.Join(postIDs(out), ","); got != "t3_u1" {
		t.Errorf("ids = %s, want t3_u1 (the NSFW item dropped)", got)
	}
	if out.Posts[0].Body != "upvoted body" || out.Posts[0].Permalink == "" {
		t.Errorf("upvoted post = %+v, want body and permalink from the list itself", out.Posts[0])
	}
	if out.NextPageToken == "" {
		t.Error("the page token was lost with the dropped item")
	}
	if got := h.fake.Calls(hydrateOp); got != 0 {
		t.Errorf("upvoted called %s %d times, want 0", hydrateOp, got)
	}
}

func TestFeedEverySourceCallsItsOperation(t *testing.T) {
	cases := []struct {
		args map[string]any
		op   string
	}{
		{map[string]any{"source": "subreddit", "name": "r/golang"}, "SubredditFeedSdui"},
		{map[string]any{"source": "popular"}, "PopularFeedSdui"},
		{map[string]any{"source": "all", "sort": "top", "time_range": "week"}, "AllFeedSdui"},
		{map[string]any{"source": "home", "sort": "best"}, "HomeFeedSdui"},
		{map[string]any{"source": "user", "name": "u/alice", "sort": "controversial", "time_range": "all"}, "SubmittedPostsFeedSdui"},
		{map[string]any{"source": "saved"}, "SavedPostsFeedSdui"},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			h := newFeedHarness(t)
			h.fake.SetOperation(tc.op, feedFixture(t, "page_last.json"))
			h.fake.SetOperation(hydrateOp, feedFixture(t, "hydrate_last.json"))

			var out feedOut
			h.result(t, feedTool, tc.args, &out)
			if got := strings.Join(postIDs(out), ","); got != "t3_a3" {
				t.Errorf("ids = %s, want t3_a3", got)
			}
			if got := h.fake.Calls(tc.op); got != 1 {
				t.Errorf("%s calls = %d, want 1", tc.op, got)
			}
		})
	}
}

func TestFeedRefusesBadArguments(t *testing.T) {
	h := newFeedHarness(t)
	h.fake.SetOperation(subredditOp, feedFixture(t, "page.json"))
	h.fake.SetOperation(hydrateOp, feedFixture(t, "hydrate_page.json"))
	var first feedOut
	h.result(t, feedTool, map[string]any{"source": "subreddit", "name": "golang"}, &first)

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"sort on saved", map[string]any{"source": "saved", "sort": "new"}, "sort does not apply"},
		{"sort on upvoted", map[string]any{"source": "upvoted", "sort": "top"}, "sort does not apply"},
		{"time range without a sort", map[string]any{"source": "popular", "time_range": "week"}, "time_range applies only"},
		{"time range with sort new", map[string]any{"source": "popular", "sort": "new", "time_range": "week"}, "time_range applies only"},
		{"subreddit without a name", map[string]any{"source": "subreddit"}, "name is required"},
		{"user without a name", map[string]any{"source": "user"}, "name is required"},
		{"a token that is not ours", map[string]any{"source": "popular", "page_token": "garbage"}, "page_token"},
		{"a token of another query", map[string]any{"source": "subreddit", "name": "rust", "page_token": first.NextPageToken}, "another feed query"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := h.fake.Requests()
			text := h.toolError(t, feedTool, tc.args, tools.CodeInvalidArgument)
			if !strings.Contains(text, tc.want) {
				t.Errorf("error = %q, want it to contain %q", text, tc.want)
			}
			if got := h.fake.Requests() - calls; got != 0 {
				t.Errorf("a refused call sent %d requests", got)
			}
		})
	}
}

func TestFeedSchemaLimitsTheEnums(t *testing.T) {
	h := newFeedHarness(t)
	for _, args := range []map[string]any{
		{"source": "multi"},
		{"source": "popular", "sort": "awarded"},
		{"source": "popular", "sort": "top", "time_range": "decade"},
	} {
		if text, isErr := h.callTool(t, feedTool, args); !isErr || !strings.Contains(text, "validating") {
			t.Errorf("%v = %q (IsError %v), want a schema refusal", args, text, isErr)
		}
	}
}

func TestHydrateSendsEachIDOnceAndDropsAnUnavailablePost(t *testing.T) {
	h := newFeedHarness(t)
	h.fake.SetOperation(hydrateOp, reddittest.Response{Body: `{"data":{"postsInfoByIds":[
		{"__typename":"SubredditPost","id":"t3_a1","postTitle":"First post"},
		{"__typename":"DeletedSubredditPost","id":"t3_a2"}]}}`})
	c := &call{a: h.a, account: "JDoe42"}

	full, err := h.a.hydrate(t.Context(), c, []string{"t3_a2", "t3_a1", "t3_a2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(full) != 1 || full["t3_a1"].Title != "First post" {
		t.Errorf("posts = %+v, want t3_a1 only", full)
	}
	var vars struct{ IDs []string }
	if err := json.Unmarshal(h.fake.LastVariables(hydrateOp), &vars); err != nil || strings.Join(vars.IDs, ",") != "t3_a1,t3_a2" {
		t.Errorf("ids = %v (%v), want each id once", vars.IDs, err)
	}

	if full, err := h.a.hydrate(t.Context(), c, nil); err != nil || len(full) != 0 {
		t.Errorf("hydrate of no id = %v, %v", full, err)
	}
	if got := h.fake.Calls(hydrateOp); got != 1 {
		t.Errorf("hydration calls = %d, want 1", got)
	}
}

package reddit

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/search"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func searchFixture(t *testing.T, name string) reddittest.Response {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "search", name))
	if err != nil {
		t.Fatal(err)
	}
	return reddittest.Response{Body: string(b)}
}

func newSearchHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).searchTool)
	h.importJDoe42(t)
	return h
}

func searchPostIDs(posts []Post) []string {
	var ids []string
	for _, p := range posts {
		ids = append(ids, p.ID)
	}
	return ids
}

func TestSearchPostsDropNSFWAndKeepThePageToken(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("SearchPosts", searchFixture(t, "posts.json"))

	var out searchOut
	h.result(t, "reddit_search", map[string]any{"query": "generics", "type": "posts"}, &out)
	if got := searchPostIDs(out.Posts); !slices.Equal(got, []string{"t3_aaa", "t3_bbb"}) {
		t.Errorf("posts = %v, want the two safe posts", got)
	}
	if out.Posts[0].Title != "Generics methods are landing" || out.Posts[0].Subreddit != "golang" || out.Posts[0].Body != "abcdefghij" {
		t.Errorf("post item = %+v", out.Posts[0])
	}
	if out.NextPageToken == "" {
		t.Error("the page token left with the dropped NSFW post")
	}

	out = searchOut{}
	h.result(t, "reddit_search", map[string]any{"query": "generics", "type": "posts", "include_nsfw": true}, &out)
	if got := searchPostIDs(out.Posts); !slices.Equal(got, []string{"t3_aaa", "t3_nsfw", "t3_bbb"}) {
		t.Errorf("posts with include_nsfw = %v", got)
	}
}

func TestSearchPageTokenRoundTrip(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("SearchPosts", searchFixture(t, "posts.json"))
	var first searchOut
	h.result(t, "reddit_search", map[string]any{"query": "generics", "type": "posts"}, &first)

	h.fake.SetOperation("SearchPosts", searchFixture(t, "posts_last_page.json"))
	var second searchOut
	h.result(t, "reddit_search", map[string]any{"query": "generics", "type": "posts", "page_token": first.NextPageToken}, &second)
	if got := searchPostIDs(second.Posts); !slices.Equal(got, []string{"t3_ccc"}) {
		t.Errorf("second page = %v", got)
	}
	if second.NextPageToken != "" {
		t.Error("the last page returned a page token")
	}

	h.toolError(t, "reddit_search", map[string]any{"query": "generics", "type": "posts", "page_token": "not-a-token"}, tools.CodeInvalidArgument)
	h.toolError(t, "reddit_search", map[string]any{"query": "generics", "type": "people", "page_token": first.NextPageToken}, tools.CodeInvalidArgument)
	for _, other := range []map[string]any{
		{"query": "something else", "type": "posts"},
		{"query": "generics", "type": "posts", "sort": "new"},
		{"query": "generics", "type": "posts", "subreddit": "golang"},
		{"query": "generics", "type": "posts", "time_range": "week"},
	} {
		other["page_token"] = first.NextPageToken
		h.toolError(t, "reddit_search", other, tools.CodeInvalidArgument)
	}
}

func TestSearchFiltersMapToGoRedditOptions(t *testing.T) {
	for _, typ := range []string{searchPosts, searchComments} {
		opts, err := searchOptions(searchIn{Query: "generics", Type: typ, Subreddit: "r/golang", TimeRange: "week", Sort: "top"})
		if err != nil {
			t.Fatal(err)
		}
		want := []search.Filter{
			{Key: search.KeySubredditNames, Value: "golang"},
			{Key: search.KeyTimeRange, Value: "week"},
		}
		if !slices.Equal(opts.Filters, want) {
			t.Errorf("%s filters = %v, want %v", typ, opts.Filters, want)
		}
		if opts.Sort != model.SearchSortTop {
			t.Errorf("%s sort = %q, want TOP", typ, opts.Sort)
		}
	}
}

func TestSearchFiltersReachReddit(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("SearchPosts", searchFixture(t, "posts.json"))
	var out searchOut
	h.result(t, "reddit_search", map[string]any{
		"query": "generics", "type": "posts", "subreddit": "r/golang", "time_range": "week",
	}, &out)
	vars := string(h.fake.LastVariables("SearchPosts"))
	for _, want := range []string{`"subreddit_names"`, `"golang"`, `"time_range"`, `"week"`} {
		if !strings.Contains(vars, want) {
			t.Errorf("SearchPosts variables miss %s: %s", want, vars)
		}
	}
}

func TestSearchRefusesWhatDoesNotApply(t *testing.T) {
	h := newSearchHarness(t)
	tests := map[string]map[string]any{
		"communities with sort":       {"type": "communities", "sort": "top"},
		"communities with subreddit":  {"type": "communities", "subreddit": "golang"},
		"communities with time_range": {"type": "communities", "time_range": "week"},
		"communities with page_token": {"type": "communities", "page_token": "x"},
		"people with sort":            {"type": "people", "sort": "new"},
		"people with subreddit":       {"type": "people", "subreddit": "golang"},
		"people with time_range":      {"type": "people", "time_range": "day"},
		"empty query":                 {"type": "posts", "query": ""},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			if _, ok := args["query"]; !ok {
				args["query"] = "generics"
			}
			before := h.fake.Requests()
			h.toolError(t, "reddit_search", args, tools.CodeInvalidArgument)
			if h.fake.Requests() != before {
				t.Error("a refused call reached Reddit")
			}
		})
	}
}

func TestSearchCommentsOnNSFWPostsAreDropped(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("SearchComments", searchFixture(t, "comments.json"))

	var out searchOut
	h.result(t, "reddit_search", map[string]any{"query": "x", "type": "comments"}, &out)
	if len(out.Comments) != 1 || out.Comments[0].ID != "t1_ok" {
		t.Fatalf("comments = %+v, want only t1_ok", out.Comments)
	}
	if c := out.Comments[0]; c.PostID != "t3_aaa" || c.Subreddit != "golang" || c.Body != "a fine comment" {
		t.Errorf("comment hit = %+v", c)
	}
	if out.NextPageToken != "" {
		t.Error("a last page returned a page token")
	}

	out = searchOut{}
	h.result(t, "reddit_search", map[string]any{"query": "x", "type": "comments", "include_nsfw": true}, &out)
	if len(out.Comments) != 2 {
		t.Errorf("comments with include_nsfw = %d, want 2", len(out.Comments))
	}
}

func TestSearchPeopleDropNSFWProfiles(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("SearchPeople", searchFixture(t, "people.json"))

	var out searchOut
	h.result(t, "reddit_search", map[string]any{"query": "s", "type": "people"}, &out)
	if len(out.People) != 1 || out.People[0].Name != "spez" || out.People[0].Karma != 1000 {
		t.Fatalf("people = %+v, want only spez", out.People)
	}
	if out.NextPageToken == "" {
		t.Error("the page token left with the dropped profile")
	}

	out = searchOut{}
	h.result(t, "reddit_search", map[string]any{"query": "s", "type": "people", "include_nsfw": true}, &out)
	if len(out.People) != 2 || !out.People[1].NSFW {
		t.Errorf("people with include_nsfw = %+v", out.People)
	}
}

func TestSearchCommunitiesAreHydratedAndHaveNoPageToken(t *testing.T) {
	h := newSearchHarness(t)
	h.fake.SetOperation("CommunitySearch", searchFixture(t, "communities.json"))
	lookups := func() {
		// One SubredditInfoByName per hit, in hit order: golang, adultsub, hidden.
		h.fake.QueueOperation("SubredditInfoByName", testdataResponse(t, "subreddit/golang.json"))
		h.fake.QueueOperation("SubredditInfoByName", testdataResponse(t, "subreddit/nsfw.json"))
		h.fake.QueueOperation("SubredditInfoByName", testdataResponse(t, "subreddit/not_found.json"))
	}
	lookups()
	calls := h.fake.Calls("SubredditInfoByName")

	var out searchOut
	h.result(t, "reddit_search", map[string]any{"query": "go", "type": "communities"}, &out)
	if len(out.Communities) != 1 {
		t.Fatalf("communities = %+v, want only golang", out.Communities)
	}
	if c := out.Communities[0]; c.Name != "golang" || c.Title != "The Go Programming Language" || c.CreatedAt == "" || c.NSFW {
		t.Errorf("community = %+v", c)
	}
	if out.NextPageToken != "" {
		t.Error("communities returned a page token")
	}
	if got := h.fake.Calls("SubredditInfoByName") - calls; got != 3 {
		t.Errorf("lookups = %d, want one per hit", got)
	}
	if h.fake.Calls("SubredditsInfoByIds") != 0 {
		t.Error("SubredditsInfoByIds is called, but it does not select isNsfw")
	}

	lookups()
	out = searchOut{}
	h.result(t, "reddit_search", map[string]any{"query": "go", "type": "communities", "include_nsfw": true}, &out)
	names := make([]string, 0, 3)
	for _, c := range out.Communities {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"golang", "adultplace", "hidden"}) {
		t.Errorf("communities with include_nsfw = %v", names)
	}
}

func TestSearchCommunitiesLookUpAtMostTenHits(t *testing.T) {
	h := newAdapterHarness(t, config.DefaultLimits.Burst, (*Adapter).searchTool)
	h.importJDoe42(t)
	var b strings.Builder
	b.WriteString(`{"data":{"targetableCommunityInfo":[`)
	for i := range 15 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"subredditInfo":{"id":"t5_%d","name":"sub%d"},"subscriberCount":1}`, i, i)
	}
	b.WriteString(`]}}`)
	h.fake.SetOperation("CommunitySearch", reddittest.Response{Body: b.String()})
	h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, "subreddit/golang.json"))

	var out searchOut
	h.result(t, "reddit_search", map[string]any{"query": "sub", "type": "communities"}, &out)
	if got := h.fake.Calls("SubredditInfoByName"); got != maxCommunityHits {
		t.Errorf("lookups = %d, want %d", got, maxCommunityHits)
	}
}

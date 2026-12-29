package reddit

import (
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	commentStatsTool = "reddit_get_comment_stats"
	commentStatsOp   = "CommentInsights"
)

const ownCommentStats = `{"data":{"commentById":{"__typename":"Comment","id":"t1_c1","score":12,"upvoteRatio":85.71428571428571,
	"awardings":[],"children":{"pageInfo":{"commentCount":0},"trees":[]},
	"commentStats":{"engagementLevel":"HIGH","viewCountTotals":{"totalCount":420},"shareCountTotals":null,
		"viewsByGeo":{"data":[{"countryCode":"IT","percent":0.3289831109011456}]}},
	"postInfo":{"__typename":"SubredditPost","id":"t3_a1","title":"First post","subreddit":{"prefixedName":"r/golang"}},
	"authorInfo":{"__typename":"Redditor","name":"JDoe42"},"content":{"preview":"preview one","richtextMedia":[]}}}}`

const statsPost = `{"data":{"postsInfoByIds":[{"__typename":"SubredditPost","id":"t3_a1","postTitle":"First post","isNsfw":false}]}}`

// withoutStats is ownCommentStats as Reddit sends it for author without stats.
func withoutStats(author string) string {
	head, rest, _ := strings.Cut(ownCommentStats, `"commentStats":`)
	_, tail, _ := strings.Cut(rest, `"postInfo":`)
	return strings.Replace(head+`"commentStats":null,"postInfo":`+tail, `"name":"JDoe42"`, `"name":"`+author+`"`, 1)
}

func commentStatsHarness(t *testing.T, body string) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).commentStatsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(commentStatsOp, reddittest.Response{Body: body})
	h.fake.SetOperation(hydrateOp, reddittest.Response{Body: statsPost})
	return h
}

func TestCommentStatsResult(t *testing.T) {
	h := commentStatsHarness(t, ownCommentStats)

	var got CommentStats
	h.result(t, commentStatsTool, map[string]any{"id": "c1"}, &got)

	want := CommentStats{
		ID: "t1_c1", Body: "preview one", PostID: "t3_a1", PostTitle: "First post", Subreddit: "golang",
		Score: 12, UpvoteRatio: 0.8571, Views: new(int64(420)),
		Countries: []CountryShare{{Country: "IT", Percent: 32.9}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stats = %+v, want %+v", got, want)
	}
}

func TestCommentStatsOnAProfile(t *testing.T) {
	h := commentStatsHarness(t, strings.Replace(ownCommentStats,
		`"SubredditPost","id":"t3_a1","title":"First post","subreddit":{"prefixedName":"r/golang"}`,
		`"ProfilePost","id":"t3_a1","title":"First post","profile":{"prefixedName":"u/JDoe42"}`, 1))
	var got CommentStats
	h.result(t, commentStatsTool, map[string]any{"id": "c1"}, &got)
	if got.Subreddit != "" || got.PostID != "t3_a1" {
		t.Errorf("stats = %+v, want an empty subreddit", got)
	}
}

func TestCommentStatsOfAnotherAuthor(t *testing.T) {
	h := commentStatsHarness(t, withoutStats("alice"))
	text := h.toolError(t, commentStatsTool, map[string]any{"id": "t1_c1"}, tools.CodeUnavailable)
	if !strings.Contains(text, "JDoe42") {
		t.Errorf("text %q does not name the Account", text)
	}
	if n := h.fake.Calls(hydrateOp); n != 0 {
		t.Errorf("the post was read %d times before the author check", n)
	}
}

func TestCommentStatsOwnCommentWithoutStats(t *testing.T) {
	h := commentStatsHarness(t, withoutStats("JDoe42"))
	text, isErr := h.callTool(t, commentStatsTool, map[string]any{"id": "t1_c1"})
	if isErr {
		t.Fatal(text)
	}
	for _, want := range []string{`"views":null`, `"shares":null`, `"score":12`, `"upvote_ratio":0.8571`, `"countries":[]`} {
		if !strings.Contains(text, want) {
			t.Errorf("result %s lacks %s", text, want)
		}
	}
}

func TestCommentStatsNSFW(t *testing.T) {
	for name, post := range map[string]string{
		"nsfw post":    strings.Replace(statsPost, `"isNsfw":false`, `"isNsfw":true`, 1),
		"deleted post": `{"data":{"postsInfoByIds":[{"__typename":"DeletedSubredditPost"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			h := commentStatsHarness(t, ownCommentStats)
			h.fake.SetOperation(hydrateOp, reddittest.Response{Body: post})
			h.toolError(t, commentStatsTool, map[string]any{"id": "c1"}, tools.CodeNotFound)

			calls := h.fake.Calls(hydrateOp)
			h.result(t, commentStatsTool, map[string]any{"id": "c1", "include_nsfw": true}, &CommentStats{})
			if n := h.fake.Calls(hydrateOp) - calls; n != 0 {
				t.Errorf("the post was read %d times with include_nsfw", n)
			}
		})
	}
}

func TestCommentStatsMissingComment(t *testing.T) {
	h := commentStatsHarness(t, `{"data":{"commentById":null}}`)
	h.toolError(t, commentStatsTool, map[string]any{"id": "c1"}, tools.CodeNotFound)

	h.fake.SetOperation(commentStatsOp, reddittest.Response{Body: `{"data":{"commentById":{"__typename":"DeletedComment"}}}`})
	h.toolError(t, commentStatsTool, map[string]any{"id": "c1"}, tools.CodeUnavailable)
}

func TestCommentStatsRefusesABadID(t *testing.T) {
	h := commentStatsHarness(t, ownCommentStats)
	h.toolError(t, commentStatsTool, map[string]any{"id": "t3_a1"}, tools.CodeInvalidArgument)
	if n := h.fake.Calls(commentStatsOp); n != 0 {
		t.Errorf("a refused call sent %d requests", n)
	}
}

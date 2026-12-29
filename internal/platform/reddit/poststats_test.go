package reddit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const creatorStatsOp = "CreatorStats"

// ownPostStats is written from the selection set of the CreatorStats document.
const ownPostStats = `{"data":{
	"postStatsById":{"__typename":"PostStats","id":"t3_abc",
		"viewCountTotals":{"totalCount":900,"availability":{"isAvailable":true}},
		"uniqueViewerCountTotals":{"totalCount":700},
		"shareAllCountTotals":{"totalCount":0,"availability":{"isAvailable":true}},
		"shareCopyCountTotals":{"totalCount":0,"availability":{"availableAt":"2026-11-04T00:00:00.000000+0000","isAvailable":false}},
		"viewCountTrends":{"data":[{"at":"2026-11-03T00:00:00.000000+0000","value":40}]},
		"viewsByGeo":{"data":[{"countryCode":"IT","percent":0.3289831109011456}],"otherPercent":0.6710168890988544},
		"subredditPostRank":{"numericRank":3,"numPosts":40}},
	"postInfoById":{"__typename":"SubredditPost","id":"t3_abc","title":"hello","isNsfw":false,"isOwnPost":true,
		"permalink":"/r/x/comments/abc/hello/","createdAt":"2026-11-02T23:00:00.000000+0000",
		"score":18,"upvoteRatio":0.8,"commentCount":24}}}`

func postStatsHarness(t *testing.T, body string) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).postStatsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(creatorStatsOp, reddittest.Response{Body: body})
	return h
}

func TestPostStatsResult(t *testing.T) {
	h := postStatsHarness(t, ownPostStats)

	var got PostStats
	h.result(t, "reddit_get_post_stats", map[string]any{"id": "abc"}, &got)

	want := PostStats{
		ID: "t3_abc", Title: "hello", Permalink: "/r/x/comments/abc/hello/", CreatedAt: "2026-11-02T23:00:00Z",
		Score: 18, UpvoteRatio: 0.8, NumComments: 24,
		Views: new(int64(900)), UniqueViewers: new(int64(700)), Shares: new(int64(0)),
		SubredditRank: &Rank{Rank: 3, Of: 40},
		Countries:     []CountryShare{{Country: "IT", Percent: 32.9}}, OtherPercent: 67.1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stats = %+v, want %+v", got, want)
	}
	var vars map[string]string
	if err := json.Unmarshal(h.fake.LastVariables(creatorStatsOp), &vars); err != nil || vars["postId"] != "t3_abc" {
		t.Errorf("variables = %v (%v), want postId t3_abc", vars, err)
	}
}

func TestPostStatsTrends(t *testing.T) {
	h := postStatsHarness(t, ownPostStats)

	var got PostStats
	h.result(t, "reddit_get_post_stats", map[string]any{"id": "abc", "include_trends": true}, &got)

	if got.Trends == nil || len(got.Trends.Views) != 1 || got.Trends.Views[0] != (TrendPoint{At: "2026-11-03T00:00:00Z", Value: 40}) {
		t.Fatalf("trends = %+v", got.Trends)
	}
	if got.Trends.Score == nil {
		t.Error("a missing series is null, want an empty list")
	}
}

func TestPostStatsOfAnotherAuthor(t *testing.T) {
	h := postStatsHarness(t, `{"data":{
		"postStatsById":{"__typename":"PostStats","id":"t3_abc","viewCountTotals":null,"viewsByGeo":null},
		"postInfoById":{"__typename":"SubredditPost","id":"t3_abc","title":"hello","isOwnPost":false}}}`)
	text := h.toolError(t, "reddit_get_post_stats", map[string]any{"id": "t3_abc"}, tools.CodeUnavailable)
	if !strings.Contains(text, "only to the author") {
		t.Errorf("text %q does not give the reason", text)
	}
}

func TestPostStatsNotFound(t *testing.T) {
	h := postStatsHarness(t, `{"data":{"postStatsById":null,"postInfoById":null}}`)
	h.toolError(t, "reddit_get_post_stats", map[string]any{"id": "t3_abc"}, tools.CodeNotFound)
}

func TestPostStatsNSFW(t *testing.T) {
	h := postStatsHarness(t, strings.Replace(ownPostStats, `"isNsfw":false`, `"isNsfw":true`, 1))
	h.toolError(t, "reddit_get_post_stats", map[string]any{"id": "abc"}, tools.CodeNotFound)

	var got PostStats
	h.result(t, "reddit_get_post_stats", map[string]any{"id": "abc", "include_nsfw": true}, &got)
	if got.Views == nil || *got.Views != 900 {
		t.Errorf("stats = %+v", got)
	}
}

func TestPostStatsRefusesABadID(t *testing.T) {
	h := postStatsHarness(t, ownPostStats)
	h.toolError(t, "reddit_get_post_stats", map[string]any{"id": "t1_comment"}, tools.CodeInvalidArgument)
	if n := h.fake.Calls(creatorStatsOp); n != 0 {
		t.Errorf("a refused call sent %d requests", n)
	}
}

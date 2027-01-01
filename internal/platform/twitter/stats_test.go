package twitter

import (
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
)

func TestGetPostStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	metric := func(name string, n int) m { return m{"metric_type": name, "metric_value": n} }
	h.fake.On(pPostStats, post(twittertest.Post("100", ada, "", m{
		"grid_metrics":  []m{metric("Impressions", 120), metric("Engagements", 9), metric("LinkClicks", 2), metric("DetailExpands", 0)},
		"video_metrics": []m{metric("VideoViews", 7), metric("VideoCompletions", 0)},
	})))
	// X did not send ProfileVisits and five numbers of the video.
	h.wantJSON(t, "x_get_post_stats", map[string]any{"post": "100"}, `{
		"id": "100", "impressions": 120, "engagements": 9, "detail_expands": 0, "link_clicks": 2, "profile_visits": null,
		"likes": 3, "replies": 2, "reposts": 1, "quotes": 0,
		"video": {"views": 7, "unique_views": null, "starts": null, "played_25_percent": null, "played_50_percent": null, "played_75_percent": null, "completions": 0}}`)

	h.fake.On(pPostStats, post(bobPost))
	h.toolError(t, "x_get_post_stats", map[string]any{"post": "200"}, `unavailable: x has no analytics of this post for account "brand": only the Account's own posts have them`)
	h.fake.On(pPostStats, post(m{}))
	h.toolError(t, "x_get_post_stats", map[string]any{"post": "200"}, "not_found: ")
}

func TestGetAccountStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	day := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC).UnixMilli()
	row := func(kind string, n int) m { return m{"count": n, "timestamp": day, "engagement_type": kind} }
	overview := func(edit m) reply {
		result := m{
			"verified_follower_count": "2", "relationship_counts": m{"followers": 0}, "hourly_backfill": []m{},
			"current_time_series": []m{row("Displayed", 150), row("Fav", 3), row("Retweet", 1), row("QuoteTweet", 1), row("ProfilePic", 4), row("TweetCreate", 2)},
		}
		for k, v := range edit {
			result[k] = v
		}
		return twittertest.Data("viewer_v2.user_results.result", result)
	}
	const head = `{"from": "2026-12-23", "to": "2026-12-29", "followers": 0, "verified_followers": 2, "impressions": 150, "engagements": 9,
		"likes": 3, "replies": null, "reposts": 2, "bookmarks": null, "shares": null, "profile_visits": 4, "posts_written": 2,
		"daily_impressions": [{"day": "2026-12-28", "value": 150}], `

	h.fake.On(pAccountStats, overview(nil))
	h.wantJSON(t, "x_get_account_stats", map[string]any{"days": 7}, head+`"follows": null, "unfollows": null, "video_views": null, "media_views": null}`)
	h.fake.On(pAccountStats, overview(m{"legacy_current_metrics": []m{{
		"timestamp":     m{"iso8601_time": "2026-12-28T00:00:00Z"},
		"metric_values": []m{{"metric_type": "Follows", "metric_value": 4}, {"metric_type": "Unfollows", "metric_value": 0}},
	}}}))
	h.wantJSON(t, "x_get_account_stats", map[string]any{"days": 7}, head+`"follows": 4, "unfollows": 0, "video_views": null, "media_views": null}`)

	h.fake.On(pAccountStats, overview(m{"verified_follower_count": nil, "relationship_counts": m{}}))
	var unknown accountStatsOut
	h.result(t, "x_get_account_stats", nil, &unknown)
	if unknown.Followers != nil || unknown.VerifiedFollowers != nil {
		t.Errorf("followers that X did not send = %+v", unknown)
	}

	var out accountStatsOut
	h.result(t, "x_get_account_stats", nil, &out)
	if out.From != "2026-12-02" {
		t.Errorf("the default period begins on %s", out.From)
	}
	h.fake.On(pAccountStats, twittertest.Data("viewer_v2.user_results.result", m{"__typename": "User"}))
	h.toolError(t, "x_get_account_stats", nil, `unavailable: x sent no analytics for account "brand"`)
}

package instagram

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	postStats     = "instagram_get_post_stats"
	accountStats  = "instagram_get_account_stats"
	audienceStats = "instagram_get_audience_stats"
)

// variables returns the variables of the newest GraphQL document.
func (h *harness) variables(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(h.lastSent().Get("variables")), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPostStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json"))
	h.fake.on(qPost, fixture(t, "post_insights.json"))
	h.wantJSON(t, postStats, map[string]any{"post": "1000"}, `{
		"id": "1000", "url": "https://www.instagram.com/p/AAAAAAAAAPo/", "kind": "photo", "views": 100, "viewers": 80, "follower_views": 60, "non_follower_views": 40,
		"likes": 5, "comments": 3, "saves": 2, "shares": 1, "reposts": 4, "follows": 6, "profile_visits": 7
	}`)
}

func TestReelStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json", `"product_type": "feed"`, `"product_type": "clips"`))
	h.fake.on(qReel, fixture(t, "reel_insights.json"))
	h.wantJSON(t, postStats, map[string]any{"post": "1000"}, `{
		"id": "1000", "url": "https://www.instagram.com/reel/AAAAAAAAAPo/", "kind": "reel", "views": 100, "viewers": 80, "follower_views": 60, "non_follower_views": 40,
		"likes": 5, "comments": 3, "saves": 2, "shares": 1, "reposts": 4, "follows": 6, "profile_visits": 7, "avg_watch_time": "4s"
	}`)
}

func TestPostStatsOfAnOldPost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json"))
	h.fake.on(qPost, fixture(t, "post_insights.json",
		`{"value": 100, "formatted_value": "100"}`, "null", `{"value": 80}`, `{"value": null}`,
		`"followers_views": 60, "non_followers_views": 40`, `"followers_views": 0, "non_followers_views": 0`))
	var got map[string]any
	h.result(t, postStats, map[string]any{"post": "1000"}, &got)
	for _, name := range []string{"views", "viewers", "follower_views", "non_follower_views"} {
		if v, ok := got[name]; !ok || v != nil {
			t.Errorf("%s = %v (present %v), want null", name, v, ok)
		}
	}
	if got["likes"] != 5.0 {
		t.Errorf("likes = %v, want 5", got["likes"])
	}
}

func TestPostStatsNeedAnOwnPost(t *testing.T) {
	const author = `"user": {"pk": 9001,`
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json", author, `"user": {"pk": 44,`))
	if n := h.sentBy(func() {
		h.toolError(t, postStats, map[string]any{"post": "1000"}, "unavailable: the post belongs to another user")
	}); n != 1 {
		t.Errorf("sent %d requests, want 1", n)
	}
	h.fake.on(pPost, fixture(t, "post.json", author, `"coauthor_producers": [{"pk": 9001}], "user": {"pk": 44,`))
	h.fake.on(qPost, fixture(t, "post_insights.json"))
	h.result(t, postStats, map[string]any{"post": "1000"}, new(postStatsOut))
}

func TestAccountStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qOverview, fixture(t, "overview.json"))
	h.wantJSON(t, accountStats, nil, `{
		"period": "this_month", "views": {"total": 200, "follower_percent": 33.33, "non_follower_percent": 66.67}, "viewers": 90,
		"interactions": {"total": 12, "followers": null, "non_followers": null}, "profile_visits": null, "link_taps": 0,
		"follows": 5, "unfollows": 7, "net_followers": -2,
		"views_by_type": [{"type": "reel", "total": 150, "followers": 50, "non_followers": 100}],
		"interactions_by_type": [{"type": "post", "total": 12, "followers": 8, "non_followers": 4}],
		"daily_views": [{"day": "2026-09-22", "value": 3}, {"day": "2026-11-07", "value": 0}]
	}`)
	if v := h.variables(t); v["period"] != "THIS_MONTH" || v["redesignEnabled"] != true {
		t.Errorf("variables = %v", v)
	}
	if !strings.Contains(h.logs.String(), `"level":"WARN","msg":"instagram analytics field missing","account":"brand","op":"insights.Overview","path":"[ig_account_insights profile_visits]"`) {
		t.Errorf("no warning:\n%s", h.logs)
	}
}

func TestAudienceStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAudience, fixture(t, "audience.json"))
	h.wantJSON(t, audienceStats, map[string]any{"period": "last_90_days"}, `{
		"period": "last_90_days", "followers": 120, "follows": 5, "unfollows": 7,
		"countries": [{"name": "Fakeland", "percent": 66.67}], "cities": [], "languages": [{"name": "Fakish", "percent": 81.23}],
		"ages": [{"range": "25-34", "percent": 41.01, "men_percent": 20.5, "women_percent": 20, "other_percent": 0.51}],
		"genders": [{"gender": "female", "percent": 51.24}, {"gender": "male", "percent": 48.76}],
		"active_hours": [{"hour": 0, "value": 2}, {"hour": 3, "value": 5}], "time_zone": "Etc/UTC"
	}`)
	if v := h.variables(t); v["period"] != "LAST_90_DAYS" || v["redesignEnabled"] != true || v["topLanguagesEnabled"] != true {
		t.Errorf("variables = %v", v)
	}
}

func TestPeriodIsCheckedBeforeTheCall(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for _, tool := range []string{accountStats, audienceStats} {
		if n := h.sentBy(func() {
			if _, isErr := h.callTool(t, tool, map[string]any{"period": "last_30_days"}); !isErr {
				t.Errorf("%s accepts last_30_days", tool)
			}
		}); n != 0 {
			t.Errorf("%s sent %d requests", tool, n)
		}
	}
}

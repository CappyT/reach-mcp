package linkedin

import (
	"strings"
	"testing"
)

const (
	postStats    = "linkedin_get_post_stats"
	contentStats = "linkedin_get_content_stats"
)

func TestPostStatsOfAnOwnPost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAnalytics, fixture(t, "post_stats.json", `"meterPercent": 40.0`, `"meterPercent": 33.33`))
	h.wantJSON(t, postStats, map[string]any{"post": activity}, `{
		"urn": "`+activity+`",
		"impressions": 1002, "members_reached": 1003, "reactions": 1008, "comments": 1009, "reposts": 1010,
		"saves": 1011, "sends": 1012, "profile_views": 15, "followers_gained": 16,
		"top_demographics": [
			{"dimension": "seniority", "label": "Fake text 16", "percent": 33.33},
			{"dimension": "industry", "label": "Fake text 18", "percent": 33.33},
			{"dimension": "location", "label": "Fake text 20", "percent": 33.33}
		]
	}`)
}

func TestPostStatsWithAnUnknownMetric(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAnalytics, fixture(t, "post_stats.json", `"Saves"`, `"Bookmarks"`))
	var got map[string]any
	h.result(t, postStats, map[string]any{"post": activity}, &got)
	if saves, ok := got["saves"]; !ok || saves != nil {
		t.Errorf("saves = %v (present %v), want null", saves, ok)
	}
	if _, ok := got["Bookmarks"]; ok {
		t.Error("the result holds the unknown metric")
	}
	if !strings.Contains(h.logs.String(), `"level":"WARN","msg":"linkedin metric label unknown","account":"main","label":"Bookmarks"`) {
		t.Errorf("no warning:\n%s", h.logs)
	}
}

func TestPostStatsBySeniority(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAnalytics, fixture(t, "post_stats.json"), fixture(t, "post_view.json"))
	h.fake.on(qBreakdown, fixture(t, "breakdown.json", `"yPercent": 0.25`, `"yPercent": 0.3333`))
	var got postStatsOut
	h.result(t, postStats, map[string]any{"post": activity, "demographics": "seniority"}, &got)
	want := Demographic{Label: "Fake text 2", Percent: 33.33, Count: 11}
	if len(got.Demographics) != 2 || got.Demographics[0] != want {
		t.Errorf("demographics = %+v, want first %+v", got.Demographics, want)
	}
	if v := h.lastSent().variables; !strings.HasPrefix(v, "(dimensionType:OCCUPATION_SENIORITY,") || !strings.Contains(v, "resultType:List(IMPRESSIONS)") {
		t.Errorf("variables = %s", v)
	}
}

func TestPostStatsWithAWithheldAudience(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAnalytics, fixture(t, "post_stats.json"))
	var got map[string]any
	h.result(t, postStats, map[string]any{"post": activity, "demographics": "job_title"}, &got)
	if groups, ok := got["demographics"].([]any); !ok || len(groups) != 0 {
		t.Errorf("demographics = %v, want an empty list", got["demographics"])
	}
}

func TestPostStatsOfAnotherMember(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qAnalytics, fixture(t, "unavailable.json"))
	h.toolError(t, postStats, map[string]any{"post": activity}, `unavailable: linkedin has no analytics of this post for account "main": only the Account's own posts have them`)
	h.refusedUnsent(t, postStats, map[string]any{"post": "hello"})
}

func TestContentStatsOfTheLast28Days(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qContent, fixture(t, "content_stats.json"))
	h.wantJSON(t, contentStats, nil, `{
		"days": 28, "metric": "impressions",
		"impressions": 1009, "members_reached": 1010,
		"change_percent": {"impressions": -12.5, "members_reached": -12.5},
		"daily": [{"day": "Day 3", "value": 12}, {"day": "Day 5", "value": 14}, {"day": "Day 7", "value": 16}],
		"top_posts": [{"urn": "`+activity+`", "text": "Fake text 17", "value": 1012, "reactions": 26, "comments": 23}]
	}`)
	if v := h.lastSent().variables; !strings.Contains(v, "timeRange:List(past_28_days)") || !strings.Contains(v, "metricType:List(IMPRESSIONS)") || !strings.Contains(v, ownID) {
		t.Errorf("variables = %s", v)
	}
}

func TestContentStatsByEngagements(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qContent, fixture(t, "content_engagements.json"))
	var got map[string]any
	h.result(t, contentStats, map[string]any{"days": 365, "metric": "engagements"}, &got)
	if got["engagements"] != 1001.0 || got["sends"] != 1013.0 || got["days"] != 365.0 || got["metric"] != "engagements" {
		t.Errorf("result = %v", got)
	}
	if _, ok := got["impressions"]; ok {
		t.Error("a counter that LinkedIn did not send is in the result")
	}
	if v := h.lastSent().variables; !strings.Contains(v, "timeRange:List(past_365_days)") || !strings.Contains(v, "metricType:List(ENGAGEMENTS)") {
		t.Errorf("variables = %s", v)
	}
}

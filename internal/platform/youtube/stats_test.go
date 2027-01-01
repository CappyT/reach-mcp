package youtube

import (
	"encoding/json"
	"strings"
	"testing"
)

// table is the answer to one analytics query.
func table(dimension, keys, metric, unit, values string) reply {
	return reply{body: `{"results":[{"key":"0","value":{"resultTable":{
		"dimensionColumns":[{"dimension":{"type":"` + dimension + `"},"strings":{"values":` + keys + `}}],
		"metricColumns":[{"metric":{"type":"` + metric + `"},"` + unit + `":{"values":` + values + `}}]}}}]}`}
}

var (
	viewsTable       = table("DAY", `["20261227","20261228"]`, "EXTERNAL_VIEWS", "counts", `["120",30]`)
	watchTable       = table("DAY", `["20261227","20261228"]`, "EXTERNAL_WATCH_TIME", "milliseconds", `["5000","1000"]`)
	subscribersTable = table("DAY", `["20261227","20261228"]`, "SUBSCRIBERS_NET_CHANGE", "counts", `[3,-1]`)
	trafficTable     = table("TRAFFIC_SOURCE_TYPE", `["YT_SEARCH"]`, "EXTERNAL_VIEWS", "counts", `[150]`)
	topTable         = table("VIDEO", `["`+listedVideo+`"]`, "EXTERNAL_VIEWS", "counts", `[100]`)
)

const periodJSON = `"views":150,"watch_time":6000,"watch_time_unit":"milliseconds","subscriber_change":2,
	"daily_views":[{"day":"2026-12-27","value":120},{"day":"2026-12-28","value":30}]`

func TestChannelStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pAnalytics, viewsTable, watchTable, subscribersTable, topTable)
	h.wantJSON(t, "youtube_get_channel_stats", nil, `{"channel_id":"`+ownChannel+`","from":"2026-12-01","to":"2026-12-28",`+periodJSON+`,
		"top_videos":[{"id":"`+listedVideo+`","url":"https://www.youtube.com/watch?v=`+listedVideo+`","views":100}]}`)

	h.fake.on(pAnalytics, viewsTable, watchTable, subscribersTable, trafficTable, topTable)
	h.wantJSON(t, "youtube_get_channel_stats", map[string]any{"days": 7, "breakdown": "traffic_source"},
		`{"channel_id":"`+ownChannel+`","from":"2026-12-22","to":"2026-12-28",`+periodJSON+`,"breakdown":[{"name":"YT_SEARCH","views":150}],
		"top_videos":[{"id":"`+listedVideo+`","url":"https://www.youtube.com/watch?v=`+listedVideo+`","views":100}]}`)
	h.toolError(t, "youtube_get_channel_stats", map[string]any{"days": 3}, `validating "arguments": `)

	h.fake.on(pAnalytics, reply{body: `{"results":[{"key":"0","value":{"failure":{"errorCode":"INVALID_ARGUMENT"}}}]}`})
	h.toolError(t, "youtube_get_channel_stats", nil, "upstream: youtube refused the query: INVALID_ARGUMENT")
}

func TestVideoStats(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	want := `{"id":"` + testVideo + `","url":"https://www.youtube.com/watch?v=` + testVideo + `","from":"2026-12-01","to":"2026-12-28",` + periodJSON + `}`
	args := map[string]any{"video": testVideo}
	for name, answer := range map[string]reply{
		"public":  player(ownChannel),
		"private": {body: `{"playabilityStatus":{"status":"LOGIN_REQUIRED","reason":"This is a private video."}}`},
	} {
		h.fake.on(pPlayer, answer)
		h.fake.on(pAnalytics, viewsTable, watchTable, subscribersTable)
		h.wantJSON(t, "youtube_get_video_stats", args, want)
		if body, _ := json.Marshal(h.last().body); !strings.Contains(string(body), `"inValues":["`+testVideo+`"]`) {
			t.Errorf("%s: the query names no video: %s", name, body)
		}
	}
	h.fake.on(pPlayer, player(otherChannel))
	if n := h.sentBy(func() {
		h.toolError(t, "youtube_get_video_stats", args, "unavailable: the video belongs to another channel")
	}); n != 1 {
		t.Errorf("sent %d requests, want the one that reads the video", n)
	}
}

// Only a video that is not available to the anonymous Account skips the check.
func TestVideoStatsNeedTheChannelOfTheVideo(t *testing.T) {
	for name, tc := range map[string]struct {
		answer reply
		want   string
	}{
		"rate limit":     {tooMany, "rate_limited: "},
		"HTTP 503":       {reply{status: 503}, "upstream: youtube answered HTTP 503"},
		"unknown layout": {reply{body: `{"x":1}`}, "upstream: youtube call failed"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pPlayer, tc.answer)
			if n := h.sentBy(func() { h.toolError(t, "youtube_get_video_stats", map[string]any{"video": testVideo}, tc.want) }); n != 1 {
				t.Errorf("sent %d requests, want the one that reads the video", n)
			}
		})
	}
}

func TestStatsOfAnAccountWithoutAChannel(t *testing.T) {
	h := newHarness(t)
	h.fake.on(pMe, in(`"header":{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Ada"}}}`))
	h.imported(t)
	h.toolError(t, "youtube_get_channel_stats", nil, `unavailable: account "brand" has no youtube channel`)
}

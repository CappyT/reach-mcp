package youtube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	defaultDays = 28
	topVideos   = 10
)

var (
	days       = []any{7, defaultDays, 90, 365}
	breakdowns = []any{"traffic_source", "country", "age", "gender", "content_type"}
	dimensions = map[string]goyoutube.Dimension{
		"traffic_source": goyoutube.ByTrafficSource,
		"country":        goyoutube.ByCountry,
		"age":            goyoutube.ByAge,
		"gender":         goyoutube.ByGender,
		"content_type":   goyoutube.ByContentType,
	}
)

type channelStatsIn struct {
	Common
	Days      int    `json:"days,omitempty" jsonschema:"length of the period that ends yesterday; default 28"`
	Breakdown string `json:"breakdown,omitempty" jsonschema:"dimension that also splits the views"`
}

type channelStatsOut struct {
	ChannelID string `json:"channel_id"`
	PeriodStats
	TopVideos []TopVideo `json:"top_videos"`
}

// PeriodStats is the analytics of a channel or a video over a period.
type PeriodStats struct {
	From  string  `json:"from"`
	To    string  `json:"to"`
	Views float64 `json:"views"`
	// WatchTime has the unit that YouTube Studio names.
	WatchTime     float64 `json:"watch_time"`
	WatchTimeUnit string  `json:"watch_time_unit,omitempty"`
	// SubscriberChange is the gained subscribers minus the lost ones.
	SubscriberChange float64 `json:"subscriber_change"`
	// DailyViews leaves out the days without data.
	DailyViews []DailyValue `json:"daily_views"`
	// Breakdown is present with the argument only.
	Breakdown []Share `json:"breakdown,omitzero"`
}

// DailyValue is a counter on one day.
type DailyValue struct {
	Day   string  `json:"day"`
	Value float64 `json:"value"`
}

// Share is the views of one group, such as YT_SEARCH or a country code.
type Share struct {
	Name  string  `json:"name"`
	Views float64 `json:"views"`
}

// TopVideo is one of the videos with the most views in the period.
type TopVideo struct {
	ID    string  `json:"id"`
	URL   string  `json:"url"`
	Views float64 `json:"views"`
}

type videoStatsIn struct {
	Common
	Video     string `json:"video" jsonschema:"URL or id of an own video"`
	Days      int    `json:"days,omitempty" jsonschema:"length of the period that ends yesterday; default 28"`
	Breakdown string `json:"breakdown,omitempty" jsonschema:"dimension that also splits the views"`
}

type videoStatsOut struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	PeriodStats
}

func (a *Adapter) channelStatsTool() server.Tool {
	return addTool(a, "youtube_get_channel_stats", channelStatsDescription, map[string][]any{"days": days, "breakdown": breakdowns}, getChannelStats)
}

func (a *Adapter) videoStatsTool() server.Tool {
	return addTool(a, "youtube_get_video_stats", videoStatsDescription, map[string][]any{"days": days, "breakdown": breakdowns}, getVideoStats)
}

func getChannelStats(ctx context.Context, c *call, in channelStatsIn) (channelStatsOut, error) {
	sess, err := c.channel(ctx)
	if err != nil {
		return channelStatsOut{}, err
	}
	q := c.period(in.Days)
	stats, err := c.periodStats(ctx, q, in.Breakdown)
	if err != nil {
		return channelStatsOut{}, err
	}
	out := channelStatsOut{ChannelID: sess.ChannelID(), PeriodStats: stats, TopVideos: []TopVideo{}}
	q.Limit = topVideos
	top, err := c.analytics(ctx, q, goyoutube.MetricViews, goyoutube.ByVideo)
	if err != nil {
		return channelStatsOut{}, err
	}
	for _, r := range top.Rows {
		out.TopVideos = append(out.TopVideos, TopVideo{ID: r.Key, URL: videoURL(r.Key), Views: r.Value})
	}
	return out, nil
}

func getVideoStats(ctx context.Context, c *call, in videoStatsIn) (videoStatsOut, error) {
	id, err := goyoutube.VideoID(in.Video)
	if err != nil {
		return videoStatsOut{}, err
	}
	sess, err := c.channel(ctx)
	if err != nil {
		return videoStatsOut{}, err
	}
	// The anonymous Account cannot read an own private video, so only the analytics
	// can tell about a video that is not available to it.
	v, err := c.video(ctx, id)
	if err != nil && !errors.Is(err, goyoutube.ErrUnavailable) {
		return videoStatsOut{}, err
	}
	if err == nil && v.ChannelID != sess.ChannelID() {
		return videoStatsOut{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("the video belongs to another channel than account %q: only the Account's own videos have analytics", c.account)}
	}
	q := c.period(in.Days)
	q.Video = id
	stats, err := c.periodStats(ctx, q, in.Breakdown)
	if err != nil {
		return videoStatsOut{}, err
	}
	return videoStatsOut{ID: id, URL: videoURL(id), PeriodStats: stats}, nil
}

// period returns a query over the days before today. Yesterday in UTC has begun
// in California, where the days of YouTube start.
func (c *call) period(days int) goyoutube.AnalyticsQuery {
	to := c.a.now().UTC().AddDate(0, 0, -1)
	return goyoutube.AnalyticsQuery{From: to.AddDate(0, 0, 1-cmp.Or(days, defaultDays)), To: to}
}

// analytics runs q for one metric and one dimension.
func (c *call) analytics(ctx context.Context, q goyoutube.AnalyticsQuery, metric goyoutube.Metric, by goyoutube.Dimension) (*goyoutube.Analytics, error) {
	q.Metric, q.By = metric, by
	return own(ctx, c, "Analytics", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Analytics, error) {
		return sess.Analytics(ctx, q)
	})
}

func (c *call) periodStats(ctx context.Context, q goyoutube.AnalyticsQuery, breakdown string) (PeriodStats, error) {
	out := PeriodStats{From: q.From.Format(time.DateOnly), To: q.To.Format(time.DateOnly), DailyViews: []DailyValue{}}
	views, err := c.analytics(ctx, q, goyoutube.MetricViews, goyoutube.ByDay)
	if err != nil {
		return PeriodStats{}, err
	}
	out.Views = total(views)
	for _, r := range views.Rows {
		out.DailyViews = append(out.DailyViews, DailyValue{Day: day(r.Key), Value: r.Value})
	}
	watch, err := c.analytics(ctx, q, goyoutube.MetricWatchTime, goyoutube.ByDay)
	if err != nil {
		return PeriodStats{}, err
	}
	out.WatchTime, out.WatchTimeUnit = total(watch), watch.Unit
	subscribers, err := c.analytics(ctx, q, goyoutube.MetricSubscribers, goyoutube.ByDay)
	if err != nil {
		return PeriodStats{}, err
	}
	out.SubscriberChange = total(subscribers)
	if breakdown == "" {
		return out, nil
	}
	split, err := c.analytics(ctx, q, goyoutube.MetricViews, dimensions[breakdown])
	if err != nil {
		return PeriodStats{}, err
	}
	out.Breakdown = []Share{}
	for _, r := range split.Rows {
		out.Breakdown = append(out.Breakdown, Share{Name: r.Key, Views: r.Value})
	}
	return out, nil
}

func total(a *goyoutube.Analytics) float64 {
	var sum float64
	for _, r := range a.Rows {
		sum += r.Value
	}
	return sum
}

// day returns a YYYYMMDD key as YYYY-MM-DD, and any other key as it is.
func day(key string) string {
	t, err := time.Parse("20060102", strings.TrimSpace(key))
	if err != nil {
		return key
	}
	return t.Format(time.DateOnly)
}

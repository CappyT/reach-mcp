package linkedin

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"

	"github.com/CappyT/go-linkedin/analytics"
	"github.com/CappyT/go-linkedin/gql"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	defaultDays   = 28
	defaultMetric = "impressions"
)

var (
	dimensions = map[string]analytics.Dimension{
		"job_title":    analytics.JobTitle,
		"location":     analytics.Location,
		"industry":     analytics.Industry,
		"seniority":    analytics.Seniority,
		"company_size": analytics.CompanySize,
	}
	ranges = map[int]analytics.Range{
		7:   analytics.Past7Days,
		14:  analytics.Past14Days,
		28:  analytics.Past28Days,
		90:  analytics.Past90Days,
		365: analytics.Past365Days,
	}
	metrics = map[string]analytics.Metric{
		"impressions": analytics.MetricImpressions,
		"engagements": analytics.MetricEngagements,
	}
	// counterNames maps the counter names of go-linkedin that differ from the
	// ones of the tools.
	counterNames = map[string]string{
		"membersReached":  "members_reached",
		"profileViews":    "profile_views",
		"followersGained": "followers_gained",
	}
)

type postStatsIn struct {
	Common
	Post         string `json:"post" jsonschema:"post URL, URN or activity id"`
	Demographics string `json:"demographics,omitempty" jsonschema:"dimension that groups the audience of the post"`
}

// postStatsOut is the analytics of one post. A nil counter is one that
// LinkedIn did not send.
type postStatsOut struct {
	URN             string           `json:"urn"`
	Impressions     *int             `json:"impressions"`
	MembersReached  *int             `json:"members_reached"`
	Reactions       *int             `json:"reactions"`
	Comments        *int             `json:"comments"`
	Reposts         *int             `json:"reposts"`
	Saves           *int             `json:"saves"`
	Sends           *int             `json:"sends"`
	ProfileViews    *int             `json:"profile_views"`
	FollowersGained *int             `json:"followers_gained"`
	TopDemographics []TopDemographic `json:"top_demographics"`
	// Demographics is present with the argument only.
	Demographics []Demographic `json:"demographics,omitzero"`
}

// TopDemographic is the largest group of one dimension.
type TopDemographic struct {
	Dimension string  `json:"dimension"`
	Label     string  `json:"label"`
	Percent   float64 `json:"percent"`
}

// Demographic is one group of the members behind the impressions.
type Demographic struct {
	Label   string  `json:"label"`
	Percent float64 `json:"percent"`
	Count   int     `json:"count"`
}

type contentStatsIn struct {
	Common
	Days   int    `json:"days,omitempty" jsonschema:"length of the period that ends today; default 28"`
	Metric string `json:"metric,omitempty" jsonschema:"metric of the daily values and the top posts; default impressions"`
}

// contentStatsOut is the analytics of all posts over a period. Each metric has
// its own set of counters, so a counter that LinkedIn did not send is absent.
type contentStatsOut struct {
	Days            int                `json:"days"`
	Metric          string             `json:"metric"`
	Impressions     *int               `json:"impressions,omitempty"`
	MembersReached  *int               `json:"members_reached,omitempty"`
	Engagements     *int               `json:"engagements,omitempty"`
	Reactions       *int               `json:"reactions,omitempty"`
	Comments        *int               `json:"comments,omitempty"`
	Reposts         *int               `json:"reposts,omitempty"`
	Saves           *int               `json:"saves,omitempty"`
	Sends           *int               `json:"sends,omitempty"`
	ProfileViews    *int               `json:"profile_views,omitempty"`
	FollowersGained *int               `json:"followers_gained,omitempty"`
	ChangePercent   map[string]float64 `json:"change_percent"`
	Daily           []DailyValue       `json:"daily"`
	TopPosts        []TopPost          `json:"top_posts"`
}

// DailyValue is the metric on one day. Day is LinkedIn's label.
type DailyValue struct {
	Day   string  `json:"day"`
	Value float64 `json:"value"`
}

// TopPost is one of the best posts for the metric.
type TopPost struct {
	URN           string `json:"urn"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	Value         int    `json:"value"`
	Reactions     int    `json:"reactions"`
	Comments      int    `json:"comments"`
}

func (a *Adapter) postStatsTool() server.Tool {
	return addTool(a, "linkedin_get_post_stats", postStatsDescription,
		map[string][]any{"demographics": {"job_title", "location", "industry", "seniority", "company_size"}}, getPostStats)
}

func (a *Adapter) contentStatsTool() server.Tool {
	return addTool(a, "linkedin_get_content_stats", contentStatsDescription,
		map[string][]any{"days": {7, 14, 28, 90, 365}, "metric": {"impressions", "engagements"}}, getContentStats)
}

func getPostStats(ctx context.Context, c *call, in postStatsIn) (postStatsOut, error) {
	urn, err := parsePost(in.Post)
	if err != nil {
		return postStatsOut{}, err
	}
	var s *analytics.PostStats
	err = c.do(ctx, opPostStats, func(ctx context.Context, gc *gql.Client) (err error) {
		s, err = analytics.New(gc).Post(ctx, urn)
		return err
	})
	if err != nil {
		return postStatsOut{}, err
	}
	c.warnUnknownMetrics(ctx, s.Counters)
	out := postStatsOut{
		URN:             s.URN,
		Impressions:     s.Impressions,
		MembersReached:  s.MembersReached,
		Reactions:       s.Reactions,
		Comments:        s.Comments,
		Reposts:         s.Reposts,
		Saves:           s.Saves,
		Sends:           s.Sends,
		ProfileViews:    s.ProfileViews,
		FollowersGained: s.FollowersGained,
		TopDemographics: []TopDemographic{},
	}
	for _, seg := range s.TopDemographics {
		for name, dim := range dimensions {
			if dim == seg.Dimension {
				out.TopDemographics = append(out.TopDemographics, TopDemographic{Dimension: name, Label: seg.Label, Percent: tools.Percent(seg.Share)})
			}
		}
	}
	if in.Demographics == "" {
		return out, nil
	}
	var segments []analytics.Segment
	err = c.do(ctx, opDemographics, func(ctx context.Context, gc *gql.Client) (err error) {
		segments, err = analytics.New(gc).Demographics(ctx, s.URN, analytics.MetricImpressions, dimensions[in.Demographics])
		return err
	})
	if err != nil {
		return postStatsOut{}, err
	}
	out.Demographics = []Demographic{}
	for _, seg := range segments {
		out.Demographics = append(out.Demographics, Demographic{Label: seg.Label, Percent: tools.Percent(seg.Share), Count: seg.Count})
	}
	return out, nil
}

func getContentStats(ctx context.Context, c *call, in contentStatsIn) (contentStatsOut, error) {
	member, err := c.member(ctx, "")
	if err != nil {
		return contentStatsOut{}, err
	}
	days, metric := cmp.Or(in.Days, defaultDays), cmp.Or(in.Metric, defaultMetric)
	var s *analytics.ContentStats
	err = c.do(ctx, "analytics.Content", func(ctx context.Context, gc *gql.Client) (err error) {
		s, err = analytics.New(gc).Content(ctx, member, ranges[days], metrics[metric])
		return err
	})
	if err != nil {
		return contentStatsOut{}, err
	}
	c.warnUnknownMetrics(ctx, s.Counters)
	out := contentStatsOut{
		Days:            days,
		Metric:          metric,
		Impressions:     s.Impressions,
		MembersReached:  s.MembersReached,
		Engagements:     s.Engagements,
		Reactions:       s.Reactions,
		Comments:        s.Comments,
		Reposts:         s.Reposts,
		Saves:           s.Saves,
		Sends:           s.Sends,
		ProfileViews:    s.ProfileViews,
		FollowersGained: s.FollowersGained,
		ChangePercent:   map[string]float64{},
		Daily:           []DailyValue{},
		TopPosts:        []TopPost{},
	}
	for name, change := range s.Change {
		out.ChangePercent[cmp.Or(counterNames[name], name)] = change
	}
	for _, p := range s.Daily {
		out.Daily = append(out.Daily, DailyValue(p))
	}
	for _, p := range s.TopPosts {
		top := TopPost{URN: p.URN, Value: p.Value, Reactions: p.Reactions, Comments: p.Comments}
		top.Text, top.TextTruncated = tools.Cut(p.Text, c.a.limits.BodyCut)
		out.TopPosts = append(out.TopPosts, top)
	}
	return out, nil
}

// warnUnknownMetrics logs the labels that go-linkedin did not match, because
// the result leaves them out.
func (c *call) warnUnknownMetrics(ctx context.Context, counters analytics.Counters) {
	for _, label := range slices.Sorted(maps.Keys(counters.Other)) {
		c.a.logger.LogAttrs(ctx, slog.LevelWarn, "linkedin metric label unknown",
			slog.String("account", c.account), slog.String("label", label))
	}
}

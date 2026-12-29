package instagram

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/graphql"
	"github.com/CappyT/go-instagram/insights"
	"github.com/CappyT/go-instagram/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const defaultPeriod = "this_month"

// periods are the values of insights.Period in lower case.
var periods = []any{
	"this_week", "last_14_days", defaultPeriod, "previous_month", "last_60_days",
	"last_90_days", "last_180_days", "last_365_days", "last_2_years",
}

type postStatsIn struct {
	Common
	Post string `json:"post" jsonschema:"permalink, shortcode or media id"`
}

// postStatsOut is the analytics of one post. The view counters are null for a
// post whose views Instagram did not compute.
type postStatsOut struct {
	ID               string `json:"id"`
	URL              string `json:"url,omitempty"`
	Kind             string `json:"kind,omitempty"`
	Views            *int   `json:"views"`
	Viewers          *int   `json:"viewers"`
	FollowerViews    *int   `json:"follower_views"`
	NonFollowerViews *int   `json:"non_follower_views"`
	Likes            int    `json:"likes"`
	Comments         int    `json:"comments"`
	Saves            int    `json:"saves"`
	Shares           int    `json:"shares"`
	Reposts          int    `json:"reposts"`
	Follows          int    `json:"follows"`
	ProfileVisits    int    `json:"profile_visits"`
	// AvgWatchTime is the text that Instagram shows for a reel.
	AvgWatchTime string `json:"avg_watch_time,omitempty"`
}

type periodIn struct {
	Common
	Period string `json:"period,omitempty" jsonschema:"days that the numbers cover; default this_month"`
}

// accountStatsOut is the analytics of the Account over a period. A nil metric
// is one that Instagram did not send.
type accountStatsOut struct {
	Period             string       `json:"period"`
	Views              ViewTotals   `json:"views"`
	Viewers            *int         `json:"viewers"`
	Interactions       FollowTotals `json:"interactions"`
	ProfileVisits      *int         `json:"profile_visits"`
	LinkTaps           *int         `json:"link_taps"`
	Follows            *int         `json:"follows"`
	Unfollows          *int         `json:"unfollows"`
	NetFollowers       *int         `json:"net_followers"`
	ViewsByType        []TypeTotals `json:"views_by_type"`
	InteractionsByType []TypeTotals `json:"interactions_by_type"`
	DailyViews         []DailyValue `json:"daily_views"`
}

// ViewTotals is the views of the Account and who they come from.
type ViewTotals struct {
	Total              *int     `json:"total"`
	FollowerPercent    *float64 `json:"follower_percent"`
	NonFollowerPercent *float64 `json:"non_follower_percent"`
}

// FollowTotals is a counter split by follower and non-follower.
type FollowTotals struct {
	Total        *int `json:"total"`
	Followers    *int `json:"followers"`
	NonFollowers *int `json:"non_followers"`
}

// TypeTotals is a counter of one content type.
type TypeTotals struct {
	Type         string `json:"type"`
	Total        int    `json:"total"`
	Followers    int    `json:"followers"`
	NonFollowers int    `json:"non_followers"`
}

// DailyValue is a counter on one day.
type DailyValue struct {
	Day   string `json:"day"`
	Value int    `json:"value"`
}

// audienceStatsOut is the followers of the Account. A nil metric is one that
// Instagram did not send.
type audienceStatsOut struct {
	Period      string        `json:"period"`
	Followers   *int          `json:"followers"`
	Follows     *int          `json:"follows"`
	Unfollows   *int          `json:"unfollows"`
	Countries   []Share       `json:"countries"`
	Cities      []Share       `json:"cities"`
	Languages   []Share       `json:"languages"`
	Ages        []AgeShare    `json:"ages"`
	Genders     []GenderShare `json:"genders"`
	ActiveHours []HourValue   `json:"active_hours"`
	// TimeZone is the zone of ActiveHours, absent when Instagram names none.
	TimeZone string `json:"time_zone,omitempty"`
}

// Share is the part of the followers in one place or language.
type Share struct {
	Name    string  `json:"name"`
	Percent float64 `json:"percent"`
}

// AgeShare is the part of the followers in one age range, split by gender.
type AgeShare struct {
	Range        string  `json:"range"`
	Percent      float64 `json:"percent"`
	MenPercent   float64 `json:"men_percent"`
	WomenPercent float64 `json:"women_percent"`
	OtherPercent float64 `json:"other_percent"`
}

// GenderShare is the part of the followers of one gender.
type GenderShare struct {
	Gender  string  `json:"gender"`
	Percent float64 `json:"percent"`
}

// HourValue is the activity of the followers from one hour of the day, summed
// over the week.
type HourValue struct {
	Hour  int     `json:"hour"`
	Value float64 `json:"value"`
}

func (a *Adapter) postStatsTool() server.Tool {
	return addTool(a, "instagram_get_post_stats", postStatsDescription, nil, getPostStats)
}

func (a *Adapter) accountStatsTool() server.Tool {
	return addTool(a, "instagram_get_account_stats", accountStatsDescription, map[string][]any{"period": periods}, getAccountStats)
}

func (a *Adapter) audienceStatsTool() server.Tool {
	return addTool(a, "instagram_get_audience_stats", audienceStatsDescription, map[string][]any{"period": periods}, getAudienceStats)
}

func getPostStats(ctx context.Context, c *call, in postStatsIn) (postStatsOut, error) {
	m, err := c.post(ctx, in.Post)
	if err != nil {
		return postStatsOut{}, err
	}
	own, err := c.ownID(ctx)
	if err != nil {
		return postStatsOut{}, err
	}
	isOwn := func(u model.User) bool { return u.UserID().String() == own }
	if (m.User == nil || !isOwn(*m.User)) && !slices.ContainsFunc(m.CoauthorProducers, isOwn) {
		return postStatsOut{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("the post belongs to another user than account %q: only the Account's own posts have analytics", c.account)}
	}
	id := m.PK.String()
	out := postStatsOut{ID: id, URL: postURL(*m), Kind: postKind(*m)}
	var views, viewers *insights.Metric
	var followerViews, nonFollowerViews model.Int
	if m.ProductType == productReel {
		r, err := stats(ctx, c, "insights.Reel", func(ctx context.Context, svc *insights.Service) (*insights.Answer[insights.Reel], error) {
			return svc.Reel(ctx, id, false)
		})
		if err != nil {
			return postStatsOut{}, err
		}
		views, viewers, followerViews, nonFollowerViews = r.TotalNullableViews, r.ViewersOrReach, r.FollowersViews, r.NonFollowersViews
		out.Likes, out.Comments, out.Saves = int(r.EngagementLikes), int(r.EngagementComments), int(r.EngagementSaves)
		out.Shares, out.Reposts = int(r.EngagementShares), int(r.EngagementReposts)
		out.Follows, out.ProfileVisits = int(r.Follows), int(r.ProfileVisits)
		if r.AvgWatchTime != nil {
			out.AvgWatchTime = r.AvgWatchTime.FormattedValue
		}
	} else {
		p, err := stats(ctx, c, "insights.Post", func(ctx context.Context, svc *insights.Service) (*insights.Answer[insights.Post], error) {
			return svc.Post(ctx, id)
		})
		if err != nil {
			return postStatsOut{}, err
		}
		views, viewers, followerViews, nonFollowerViews = p.TotalNullableViews, p.ViewersOrReach, p.FollowersViews, p.NonFollowersViews
		out.Likes, out.Comments, out.Saves = int(p.EngagementLikes), int(p.EngagementComments), int(p.EngagementSaves)
		out.Shares, out.Reposts = int(p.EngagementShares), int(p.EngagementReposts)
		out.Follows, out.ProfileVisits = int(p.Follows), int(p.ProfileVisits)
	}
	out.Views, out.Viewers = count(views), count(viewers)
	// Without views Instagram sends 0 for the split.
	if out.Views != nil {
		out.FollowerViews, out.NonFollowerViews = new(int(followerViews)), new(int(nonFollowerViews))
	}
	return out, nil
}

func getAccountStats(ctx context.Context, c *call, in periodIn) (accountStatsOut, error) {
	period := cmp.Or(in.Period, defaultPeriod)
	o, err := stats(ctx, c, "insights.Overview", func(ctx context.Context, svc *insights.Service) (*insights.Answer[insights.Overview], error) {
		return svc.Overview(ctx, insights.OverviewOptions{Timeframe: timeframe(period), Redesign: true})
	})
	if err != nil {
		return accountStatsOut{}, err
	}
	out := accountStatsOut{
		Period:             period,
		Viewers:            count(o.ViewersOrReach),
		ProfileVisits:      count(o.ProfileVisits),
		LinkTaps:           count(o.BioLinkTaps),
		ViewsByType:        []TypeTotals{},
		InteractionsByType: []TypeTotals{},
		DailyViews:         []DailyValue{},
	}
	if v := o.AccountViewsCount; v != nil {
		out.Views.Total = count(v.Total)
		if split := v.FollowTypeBreakdown; split != nil {
			out.Views.FollowerPercent, out.Views.NonFollowerPercent = fraction(split.Follower), fraction(split.NonFollower)
		}
	}
	if i := o.InteractionsCount; i != nil {
		out.Interactions = FollowTotals{Total: count(i.Total), Followers: count(i.Follower), NonFollowers: count(i.NonFollower)}
	}
	if g := o.FollowerGrowth; g != nil {
		out.Follows, out.Unfollows, out.NetFollowers = count(g.Follows), count(g.Unfollows), count(g.Total)
	}
	if v := o.AccountViewsByContentType; v != nil {
		for _, e := range v.Entries {
			out.ViewsByType = append(out.ViewsByType, TypeTotals{e.ContentType, round(e.Total), round(e.FollowerCount), round(e.NonFollowerCount)})
		}
	}
	if i := o.InteractionsByContentType; i != nil && i.TotalBreakdown != nil {
		for _, e := range i.TotalBreakdown.Entries {
			out.InteractionsByType = append(out.InteractionsByType, TypeTotals{e.ContentType, round(e.Total), round(e.FollowerCount), round(e.NonFollowerCount)})
		}
	}
	if o.ViewsOverTime != nil {
		for _, p := range o.ViewsOverTime.DataPoints {
			// A day starts at midnight in California, which is the same date in UTC.
			day := time.Unix(p.Timestamp.Int64(), 0).UTC().Format(time.DateOnly)
			out.DailyViews = append(out.DailyViews, DailyValue{Day: day, Value: int(p.Value)})
		}
	}
	return out, nil
}

func getAudienceStats(ctx context.Context, c *call, in periodIn) (audienceStatsOut, error) {
	period := cmp.Or(in.Period, defaultPeriod)
	a, err := stats(ctx, c, "insights.Audience", func(ctx context.Context, svc *insights.Service) (*insights.Answer[insights.Audience], error) {
		return svc.Audience(ctx, insights.AudienceOptions{Timeframe: timeframe(period), Redesign: true, TopLanguages: true})
	})
	if err != nil {
		return audienceStatsOut{}, err
	}
	out := audienceStatsOut{
		Period:      period,
		Followers:   count(a.FollowerCount),
		Countries:   places(a.TopCountries),
		Cities:      places(a.TopCities),
		Languages:   []Share{},
		Ages:        []AgeShare{},
		Genders:     []GenderShare{},
		ActiveHours: []HourValue{},
	}
	if g := a.FollowerGrowth; g != nil {
		out.Follows, out.Unfollows = count(g.Follows), count(g.Unfollows)
	}
	for _, l := range a.TopLanguages {
		if isPlaceholder(l.ID, l.Name) {
			continue
		}
		var share float64
		for _, seg := range l.Segments {
			share += seg.Value
		}
		out.Languages = append(out.Languages, Share{Name: l.Name, Percent: tools.Percent(share)})
	}
	if a.AgeDemographics != nil {
		for _, e := range a.AgeDemographics.Entries {
			out.Ages = append(out.Ages, AgeShare{
				Range: e.AgeRange, Percent: percent(e.Percentage),
				MenPercent: percent(e.MenPercentage), WomenPercent: percent(e.WomenPercentage), OtherPercent: percent(e.OtherPercentage),
			})
		}
	}
	for _, g := range a.GenderDemographics {
		out.Genders = append(out.Genders, GenderShare{Gender: strings.ToLower(g.Gender), Percent: tools.Percent(g.Percentage)})
	}
	if a.ActiveTimes != nil {
		out.TimeZone = a.ActiveTimes.AppliedTimezone
		hours := map[int]float64{}
		for _, slot := range a.ActiveTimes.Slots {
			hours[int(slot.Hour)] += slot.Value
		}
		for _, hour := range slices.Sorted(maps.Keys(hours)) {
			out.ActiveHours = append(out.ActiveHours, HourValue{Hour: hour, Value: hours[hour]})
		}
	}
	return out, nil
}

// stats runs one insights document. It logs each field that Instagram left out
// with an error, and returns the rest.
func stats[T any](ctx context.Context, c *call, op string, fn func(context.Context, *insights.Service) (*insights.Answer[T], error)) (T, error) {
	var answer *insights.Answer[T]
	err := c.do(ctx, op, func(ctx context.Context, sess *goinstagram.Session) (err error) {
		answer, err = fn(ctx, sess.Insights())
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	for _, e := range answer.Errors {
		c.warnMissing(ctx, op, e)
	}
	return answer.Data, nil
}

func (c *call) warnMissing(ctx context.Context, op string, e graphql.ErrorDetail) {
	c.a.logger.LogAttrs(ctx, slog.LevelWarn, "instagram analytics field missing",
		slog.String("account", c.account), slog.String("op", op), slog.String("path", fmt.Sprint(e.Path)))
}

// timeframe returns the days of a value of periods.
func timeframe(period string) insights.Timeframe {
	return insights.Timeframe{Period: insights.Period(strings.ToUpper(period))}
}

func round(v float64) int { return int(math.Round(v)) }

// percent rounds a percentage to two decimals.
func percent(v float64) float64 { return tools.Percent(v / 100) }

// count returns the value of a counter, or nil when Instagram sent none.
func count(m *insights.Metric) *int {
	if m == nil || m.Value == nil {
		return nil
	}
	return new(round(*m.Value))
}

// fraction returns the value of a fraction as a percentage, or nil when
// Instagram sent none.
func fraction(m *insights.Metric) *float64 {
	if m == nil || m.Value == nil {
		return nil
	}
	return new(tools.Percent(*m.Value))
}

func places(entries []insights.LocationEntry) []Share {
	out := []Share{}
	for _, e := range entries {
		if !isPlaceholder(e.ID, e.Name) {
			out = append(out, Share{Name: e.Name, Percent: percent(e.Percentage)})
		}
	}
	return out
}

// isPlaceholder reports a row that Instagram sends to an Account with too few
// followers.
func isPlaceholder(id model.ID, name string) bool { return id == "" && name == "--" }

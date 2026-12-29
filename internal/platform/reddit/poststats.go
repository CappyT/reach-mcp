package reddit

import (
	"context"
	"fmt"
	"math"

	"github.com/CappyT/go-reddit/awards"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type postStatsIn struct {
	Common
	ID            string `json:"id" jsonschema:"id of a post by the Account, with or without the t3_ prefix"`
	IncludeTrends bool   `json:"include_trends,omitempty" jsonschema:"include the time series; default false"`
}

// PostStats is the author-facing analytics of one post. A nil counter is one
// that Reddit has not computed.
type PostStats struct {
	ID            string         `json:"id" reddit:"Post.ID"`
	Title         string         `json:"title" reddit:"Post.Title"`
	Permalink     string         `json:"permalink" reddit:"Post.Permalink"`
	CreatedAt     string         `json:"created_at" reddit:"Post.CreatedAt"`
	Score         int64          `json:"score" reddit:"Post.Score"`
	UpvoteRatio   float64        `json:"upvote_ratio" reddit:"Post.UpvoteRatio"`
	NumComments   int64          `json:"num_comments" reddit:"Post.CommentCount"`
	Views         *int64         `json:"views" reddit:"PostStats.ViewCountTotals"`
	UniqueViewers *int64         `json:"unique_viewers" reddit:"PostStats.UniqueViewerCountTotals"`
	Shares        *int64         `json:"shares" reddit:"PostStats.ShareAllCountTotals"`
	LinkCopies    *int64         `json:"link_copies" reddit:"PostStats.ShareCopyCountTotals"`
	SubredditRank *Rank          `json:"subreddit_rank" reddit:"PostStats.SubredditPostRank"`
	ProfileRank   *Rank          `json:"profile_rank" reddit:"PostStats.ProfilePostRank"`
	Countries     []CountryShare `json:"countries" reddit:"PostStats.ViewsByGeo.Data"`
	OtherPercent  float64        `json:"other_percent" reddit:"PostStats.ViewsByGeo.OtherPercent"`
	Trends        *Trends        `json:"trends,omitempty"`
}

// Rank is the position of a post among a set of posts.
type Rank struct {
	Rank int64 `json:"rank" reddit:"PostRank.NumericRank"`
	Of   int64 `json:"of" reddit:"PostRank.NumPosts"`
}

// CountryShare is the share of the views from one country, 0 to 100.
type CountryShare struct {
	Country string  `json:"country" reddit:"GeoSplit.Data.CountryCode"`
	Percent float64 `json:"percent" reddit:"GeoSplit.Data.Percent"`
}

// Trends are the time series of a post.
type Trends struct {
	Views         []TrendPoint `json:"views" reddit:"PostStats.ViewCountTrends"`
	UniqueViewers []TrendPoint `json:"unique_viewers" reddit:"PostStats.UniqueViewerCountTrends"`
	Score         []TrendPoint `json:"score" reddit:"PostStats.ScoreTrends"`
	Comments      []TrendPoint `json:"comments" reddit:"PostStats.CommentCountTrends"`
	Shares        []TrendPoint `json:"shares" reddit:"PostStats.ShareCountTrends"`
}

// TrendPoint is one sample of a time series.
type TrendPoint struct {
	At    string `json:"at" reddit:"StatPoint.At"`
	Value int64  `json:"value" reddit:"StatPoint.Value"`
}

func (a *Adapter) postStatsTool() server.Tool {
	return addTool(a, "reddit_get_post_stats",
		"Get the analytics of one of the Account's own posts: views, unique viewers, shares, upvote ratio, rank and views by country. A null counter is not computed by Reddit, and the time series of an old post are empty. List the Account's posts with reddit_get_feed source user.",
		nil, getPostStats)
}

func getPostStats(ctx context.Context, c *call, in postStatsIn) (PostStats, error) {
	id, err := posts.NormalizeID(in.ID)
	if err != nil {
		return PostStats{}, tools.Invalid(err.Error())
	}
	var cs *awards.CreatorStats
	err = c.do(ctx, "CreatorStats", func(ctx context.Context, gc *gql.Client) (err error) {
		cs, err = awards.PostStats(ctx, gc, id)
		return err
	})
	if err != nil {
		return PostStats{}, err
	}
	if cs.Post != nil && cs.Post.IsNsfw && !c.nsfw {
		return PostStats{}, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("post %q not found", id)}
	}
	// For a post of another author Reddit sends stats with every counter null.
	if cs.Stats == nil || cs.Post != nil && !cs.Post.IsOwnPost {
		return PostStats{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("reddit has no analytics of post %q for account %q; it gives them only to the author", id, c.account)}
	}
	return newPostStats(id, cs, in.IncludeTrends), nil
}

func newPostStats(id string, cs *awards.CreatorStats, trends bool) PostStats {
	s := cs.Stats
	out := PostStats{
		ID:            id,
		Views:         statTotal(s.ViewCountTotals),
		UniqueViewers: statTotal(s.UniqueViewerCountTotals),
		Shares:        statTotal(s.ShareAllCountTotals),
		LinkCopies:    statTotal(s.ShareCopyCountTotals),
		SubredditRank: newRank(s.SubredditPostRank),
		ProfileRank:   newRank(s.ProfilePostRank),
		Countries:     countryShares(s.ViewsByGeo),
	}
	if p := cs.Post; p != nil {
		out.Title = p.Title
		out.Permalink = p.Permalink
		out.CreatedAt = timeString(p.CreatedAt)
		out.Score = p.Score.Int64()
		out.UpvoteRatio = p.UpvoteRatio
		out.NumComments = p.CommentCount.Int64()
	}
	if g := s.ViewsByGeo; g != nil {
		out.OtherPercent = percent(g.OtherPercent)
	}
	if trends {
		out.Trends = &Trends{
			Views:         trendPoints(s.ViewCountTrends),
			UniqueViewers: trendPoints(s.UniqueViewerCountTrends),
			Score:         trendPoints(s.ScoreTrends),
			Comments:      trendPoints(s.CommentCountTrends),
			Shares:        trendPoints(s.ShareCountTrends),
		}
	}
	return out
}

func countryShares(g *model.GeoSplit) []CountryShare {
	out := []CountryShare{}
	if g == nil {
		return out
	}
	for _, d := range g.Data {
		out = append(out, CountryShare{Country: d.CountryCode, Percent: percent(d.Percent)})
	}
	return out
}

// percent turns the fraction that Reddit sends into a percentage with two
// decimals.
func percent(fraction float64) float64 {
	return math.Round(fraction*10000) / 100
}

// statTotal returns nil for a counter that Reddit marks as not available, so
// that it does not read as zero.
func statTotal(t *model.StatTotal) *int64 {
	if t == nil || (t.Availability != nil && !t.Availability.IsAvailable) {
		return nil
	}
	return new(t.TotalCount.Int64())
}

func newRank(r *model.PostRank) *Rank {
	if r == nil {
		return nil
	}
	return &Rank{Rank: r.NumericRank.Int64(), Of: r.NumPosts.Int64()}
}

func trendPoints(t *model.StatTrend) []TrendPoint {
	out := []TrendPoint{}
	if t == nil {
		return out
	}
	for _, p := range t.Data {
		out = append(out, TrendPoint{At: timeString(p.At), Value: p.Value.Int64()})
	}
	return out
}

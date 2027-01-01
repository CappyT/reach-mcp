package twitter

import (
	"cmp"
	"context"
	"time"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/analytics"

	"github.com/CappyT/reach-mcp/internal/server"
)

const defaultDays = 28

var days = []any{7, 14, defaultDays, 90, 365}

// postStatsOut is the analytics of one post. A nil number is one that X did not
// send.
type postStatsOut struct {
	ID            string      `json:"id"`
	Impressions   *int64      `json:"impressions"`
	Engagements   *int64      `json:"engagements"`
	DetailExpands *int64      `json:"detail_expands"`
	LinkClicks    *int64      `json:"link_clicks"`
	ProfileVisits *int64      `json:"profile_visits"`
	Likes         *int64      `json:"likes"`
	Replies       *int64      `json:"replies"`
	Reposts       *int64      `json:"reposts"`
	Quotes        *int64      `json:"quotes"`
	Video         *VideoStats `json:"video,omitempty"`
}

// VideoStats is the analytics of the video of a post.
type VideoStats struct {
	Views       *int64 `json:"views"`
	UniqueViews *int64 `json:"unique_views"`
	Starts      *int64 `json:"starts"`
	Played25    *int64 `json:"played_25_percent"`
	Played50    *int64 `json:"played_50_percent"`
	Played75    *int64 `json:"played_75_percent"`
	Completions *int64 `json:"completions"`
}

type accountStatsIn struct {
	Common
	Days int `json:"days,omitempty" jsonschema:"length of the period that ends today in UTC; default 28"`
}

// accountStatsOut is the analytics of all posts of the Account over a period. A
// nil number is one that X did not send.
type accountStatsOut struct {
	From              string `json:"from"`
	To                string `json:"to"`
	Followers         *int64 `json:"followers"`
	VerifiedFollowers *int64 `json:"verified_followers"`
	Impressions       *int64 `json:"impressions"`
	Engagements       *int64 `json:"engagements"`
	Likes             *int64 `json:"likes"`
	Replies           *int64 `json:"replies"`
	// Reposts includes the quotes.
	Reposts       *int64 `json:"reposts"`
	Bookmarks     *int64 `json:"bookmarks"`
	Shares        *int64 `json:"shares"`
	ProfileVisits *int64 `json:"profile_visits"`
	Follows       *int64 `json:"follows"`
	Unfollows     *int64 `json:"unfollows"`
	VideoViews    *int64 `json:"video_views"`
	MediaViews    *int64 `json:"media_views"`
	// PostsWritten counts the posts, quotes and replies of the Account.
	PostsWritten *int64 `json:"posts_written"`
	// DailyImpressions leaves out the days without a number.
	DailyImpressions []DailyValue `json:"daily_impressions"`
}

// DailyValue is a counter on one day.
type DailyValue struct {
	Day   string `json:"day"`
	Value int64  `json:"value"`
}

func (a *Adapter) postStatsTool() server.Tool {
	return addTool(a, "x_get_post_stats", postStatsDescription, nil,
		func(ctx context.Context, c *call, in postIn) (postStatsOut, error) {
			id, err := parsePostID("post", in.Post)
			if err != nil {
				return postStatsOut{}, err
			}
			s, err := get(ctx, c, opPostStats, func(ctx context.Context, sess *gotwitter.Session) (*analytics.PostStats, error) {
				return sess.Analytics().Post(ctx, id)
			})
			if err != nil {
				return postStatsOut{}, err
			}
			out := postStatsOut{
				ID: s.PostID, Impressions: s.Impressions, Engagements: s.Engagements,
				DetailExpands: s.DetailExpands, LinkClicks: s.LinkClicks, ProfileVisits: s.ProfileVisits,
				Likes: s.Likes, Replies: s.Replies, Reposts: s.Reposts, Quotes: s.Quotes,
			}
			if v := s.Video; v != nil {
				out.Video = new(VideoStats(*v))
			}
			return out, nil
		})
}

func (a *Adapter) accountStatsTool() server.Tool {
	return addTool(a, "x_get_account_stats", accountStatsDescription, map[string][]any{"days": days},
		func(ctx context.Context, c *call, in accountStatsIn) (accountStatsOut, error) {
			to := a.now().UTC()
			from := to.AddDate(0, 0, 1-cmp.Or(in.Days, defaultDays))
			o, err := get(ctx, c, opAccountStats, func(ctx context.Context, sess *gotwitter.Session) (*analytics.Overview, error) {
				return sess.Analytics().Account(ctx, from, to)
			})
			if err != nil {
				return accountStatsOut{}, err
			}
			t := o.Total
			out := accountStatsOut{
				From: from.Format(time.DateOnly), To: to.Format(time.DateOnly),
				Followers: o.Followers, VerifiedFollowers: o.VerifiedFollowers,
				Impressions: t.Impressions, Engagements: t.Engagements, Likes: t.Likes, Replies: t.Replies, Reposts: t.Reposts,
				Bookmarks: t.Bookmarks, Shares: t.Shares, ProfileVisits: t.ProfileVisits, PostsWritten: t.Written,
				Follows: t.Follows, Unfollows: t.Unfollows, VideoViews: t.VideoViews, MediaViews: t.MediaViews,
				DailyImpressions: []DailyValue{},
			}
			for _, d := range o.Days {
				if d.Impressions != nil {
					out.DailyImpressions = append(out.DailyImpressions, DailyValue{Day: d.Date.Format(time.DateOnly), Value: *d.Impressions})
				}
			}
			return out, nil
		})
}

package reddit

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/CappyT/go-reddit/comments"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/insights"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type commentStatsIn struct {
	Common
	ID string `json:"id" jsonschema:"id of a comment by the Account, with or without the t1_ prefix"`
}

// CommentStats is the author-facing analytics of one comment. A nil counter is
// one that Reddit has not computed.
type CommentStats struct {
	ID          string         `json:"id" reddit:"insights.Comment.ID"`
	Body        string         `json:"body" reddit:"insights.Comment.Content.Preview"`
	PostID      string         `json:"post_id" reddit:"insights.Comment.PostInfo.ID"`
	PostTitle   string         `json:"post_title" reddit:"insights.Comment.PostInfo.Title"`
	Subreddit   string         `json:"subreddit" reddit:"insights.Comment.PostInfo.Subreddit.PrefixedName"`
	Score       int64          `json:"score" reddit:"insights.Comment.Score"`
	UpvoteRatio float64        `json:"upvote_ratio" reddit:"insights.Comment.UpvoteRatio"`
	Views       *int64         `json:"views" reddit:"CommentStats.ViewCountTotals"`
	Shares      *int64         `json:"shares" reddit:"CommentStats.ShareCountTotals"`
	Countries   []CountryShare `json:"countries" reddit:"CommentStats.ViewsByGeo.Data"`
}

func (a *Adapter) commentStatsTool() server.Tool {
	return addTool(a, "reddit_get_comment_stats",
		"Get the analytics of one of the Account's own comments: views, shares, upvote ratio and views by country. List the Account's comments with reddit_get_user_comments.",
		nil, a.getCommentStats)
}

func (a *Adapter) getCommentStats(ctx context.Context, c *call, in commentStatsIn) (CommentStats, error) {
	id, err := comments.NormalizeID(in.ID)
	if err != nil {
		return CommentStats{}, tools.Invalid(err.Error())
	}
	var cm *insights.Comment
	err = c.do(ctx, "CommentInsights", func(ctx context.Context, gc *gql.Client) (err error) {
		cm, err = insights.CommentInsights(ctx, gc, id)
		return err
	})
	if err != nil {
		return CommentStats{}, err
	}
	// Reddit sends no stats for a comment of another author, and for an own
	// comment that has none yet.
	if cm.Stats == nil && (cm.AuthorInfo == nil || !strings.EqualFold(cm.AuthorInfo.Name, c.account)) {
		return CommentStats{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("reddit has no analytics of comment %q for account %q; it gives them only to the author", id, c.account)}
	}
	out := CommentStats{
		ID:          id,
		Score:       cm.Score.Int64(),
		UpvoteRatio: math.Round(cm.UpvoteRatio*100) / 10000,
		Countries:   []CountryShare{},
	}
	if p := cm.PostInfo; p != nil {
		out.PostID, out.PostTitle = p.ID, p.Title
		if p.Subreddit != nil {
			out.Subreddit = unprefixed(p.Subreddit.PrefixedName)
		}
	}
	if !c.nsfw {
		var postIDs []string
		if out.PostID != "" {
			postIDs = []string{out.PostID}
		}
		posts, err := a.hydrate(ctx, c, postIDs)
		if err != nil {
			return CommentStats{}, err
		}
		if hiddenPost(posts, out.PostID) {
			return CommentStats{}, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("comment %q not found", id)}
		}
	}
	if cm.Content != nil {
		out.Body = cm.Content.Preview
	}
	if s := cm.Stats; s != nil {
		out.Views = statTotal(s.ViewCountTotals)
		out.Shares = statTotal(s.ShareCountTotals)
		out.Countries = countryShares(s.ViewsByGeo)
	}
	return out, nil
}

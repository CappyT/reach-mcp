package reddit

import (
	"context"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/users"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type userCommentsIn struct {
	Common
	Name      string `json:"name" jsonschema:"username, with or without the u/ prefix"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page of the same user"`
}

// UserComment is one comment of a user. Views is nil when Reddit sends no
// view count.
type UserComment struct {
	CommentHit
	Permalink string `json:"permalink" reddit:"Comment.Permalink"`
	Views     *int64 `json:"views" reddit:"Comment.Stats.ViewCountTotals"`
}

type userCommentsOut struct {
	Comments      []UserComment `json:"comments"`
	NextPageToken string        `json:"next_page_token,omitempty"`
	Untrusted     bool          `json:"untrusted"`
}

// userCommentsToken binds the cursor to the user it pages.
type userCommentsToken struct {
	Name  string `json:"n"`
	After string `json:"a"`
}

func (a *Adapter) userCommentsTool() server.Tool {
	return addTool(a, "reddit_get_user_comments",
		"Read one page of a user's comments, newest first, with the post of each. views is set only for the Account's own comments."+untrustedNote,
		nil, a.getUserComments)
}

func (a *Adapter) getUserComments(ctx context.Context, c *call, in userCommentsIn) (userCommentsOut, error) {
	var opts users.CommentOptions
	if in.PageToken != "" {
		var tok userCommentsToken
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return userCommentsOut{}, err
		}
		if tok.Name != in.Name || tok.After == "" {
			return userCommentsOut{}, tools.Invalid("page_token belongs to another user")
		}
		opts.After = tok.After
	}
	var page *users.CommentPage
	err := c.do(ctx, "SubmittedComments", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = users.Comments(ctx, gc, in.Name, opts)
		return err
	})
	if err != nil {
		return userCommentsOut{}, err
	}

	var commentIDs, postIDs []string
	for _, cm := range page.Comments {
		if cm.ID != "" {
			commentIDs = append(commentIDs, cm.ID)
		}
		if cm.PostInfo != nil && cm.PostInfo.ID != "" {
			postIDs = append(postIDs, cm.PostInfo.ID)
		}
	}
	full, err := liveComments(ctx, c, commentIDs)
	if err != nil {
		return userCommentsOut{}, err
	}
	var posts map[string]Post
	if !c.nsfw {
		if posts, err = a.hydrate(ctx, c, postIDs); err != nil {
			return userCommentsOut{}, err
		}
	}

	out := userCommentsOut{Comments: []UserComment{}, Untrusted: true}
	for _, cm := range page.Comments {
		if !c.nsfw && (cm.PostInfo == nil || hiddenPost(posts, cm.PostInfo.ID)) {
			continue
		}
		if live, ok := full[cm.ID]; ok {
			cm.Content, cm.AuthorInfo, cm.Permalink = live.Content, live.AuthorInfo, live.Permalink
		} else {
			cm.AuthorInfo = &model.Redditor{Name: users.Normalize(in.Name)}
			if cm.Content != nil {
				cm.Content.Markdown = cm.Content.Preview
			}
		}
		item := UserComment{CommentHit: newCommentHit(cm, a.limits.BodyCut), Permalink: cm.Permalink}
		if p := cm.PostInfo; p != nil && p.Subreddit != nil {
			item.Subreddit = unprefixed(p.Subreddit.PrefixedName)
		}
		if cm.Stats != nil {
			item.Views = statTotal(cm.Stats.ViewCountTotals)
		}
		out.Comments = append(out.Comments, item)
	}
	if page.PageInfo.HasNextPage && page.PageInfo.EndCursor != "" {
		out.NextPageToken = tools.EncodePageToken(userCommentsToken{Name: in.Name, After: page.PageInfo.EndCursor})
	}
	return out, nil
}

// unprefixed returns the name of a subreddit from its r/name form.
func unprefixed(name string) string { return strings.TrimPrefix(name, "r/") }

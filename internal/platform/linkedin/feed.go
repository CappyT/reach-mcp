package linkedin

import (
	"context"
	"slices"

	"github.com/CappyT/go-linkedin/feed"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"

	"github.com/CappyT/reach-mcp/internal/server"
)

const feedTool = "linkedin_get_feed"

type feedIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// postsOut is one page of posts.
type postsOut struct {
	Untrusted     bool   `json:"untrusted"`
	Posts         []Post `json:"posts"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) feedTool() server.Tool {
	return addTool(a, feedTool, feedDescription, nil, getFeed)
}

func getFeed(ctx context.Context, c *call, in feedIn) (postsOut, error) {
	tok, err := readPageToken(in.PageToken, feedTool)
	if err != nil {
		return postsOut{}, err
	}
	var page *model.PostPage
	err = c.do(ctx, "feed.MainFeed", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = feed.New(gc).MainFeed(ctx, tok.options())
		return err
	})
	if err != nil {
		return postsOut{}, err
	}
	posts := slices.DeleteFunc(page.Posts, func(p model.Post) bool { return p.Sponsored })
	return postsOut{Untrusted: true, Posts: newPosts(posts, c.a.limits.BodyCut), NextPageToken: tok.next(page.Next)}, nil
}

package linkedin

import (
	"context"
	"maps"

	"github.com/CappyT/go-linkedin/feed"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type postIn struct {
	Common
	Post string `json:"post" jsonschema:"post URL, URN or activity id"`
}

type postOut struct {
	Untrusted bool `json:"untrusted"`
	Post
	ReactionsByType map[string]int `json:"reactions_by_type"`
}

func (a *Adapter) postTool() server.Tool {
	return addTool(a, "linkedin_get_post", postDescription, nil, getPost)
}

func getPost(ctx context.Context, c *call, in postIn) (postOut, error) {
	urn, err := parsePost(in.Post)
	if err != nil {
		return postOut{}, err
	}
	p, err := c.post(ctx, urn)
	if err != nil {
		return postOut{}, err
	}
	out := postOut{Untrusted: true, Post: newPost(*p, c.a.limits.BodyCut), ReactionsByType: map[string]int{}}
	maps.Copy(out.ReactionsByType, p.ReactionsByType)
	return out, nil
}

// parsePost returns the URN of the post that ref names.
func parsePost(ref string) (string, error) {
	urn, err := model.ParsePostRef(ref)
	if err != nil {
		return "", tools.Invalid(err.Error())
	}
	return urn, nil
}

func (c *call) post(ctx context.Context, urn string) (*model.Post, error) {
	var p *model.Post
	err := c.do(ctx, opPost, func(ctx context.Context, gc *gql.Client) (err error) {
		p, err = feed.New(gc).Post(ctx, urn)
		return err
	})
	return p, err
}

package reddit

import (
	"context"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxPostIDs = 25

type postsIn struct {
	Common
	IDs []string `json:"ids" jsonschema:"post ids, with or without the t3_ prefix"`
}

type postsOut struct {
	Posts []Post `json:"posts"`
}

func (a *Adapter) postsTool() server.Tool {
	return addTool(a, "reddit_get_posts",
		"Get full Reddit posts by id, with body and link. Posts that are deleted, unavailable or NSFW (unless include_nsfw) are left out.",
		func(tool *mcp.Tool) {
			s := schemaFor[postsIn]()
			s.Properties["ids"].MinItems = new(1)
			s.Properties["ids"].MaxItems = new(maxPostIDs)
			tool.InputSchema = s
		},
		func(ctx context.Context, c *call, in postsIn) (postsOut, error) {
			if len(in.IDs) == 0 || len(in.IDs) > maxPostIDs {
				return postsOut{}, tools.Invalid("ids must hold 1 to 25 post ids")
			}
			for _, id := range in.IDs {
				if _, err := posts.NormalizeID(id); err != nil {
					return postsOut{}, tools.Invalid(err.Error())
				}
			}
			var found []Post
			err := c.do(ctx, "PostsByIds", func(ctx context.Context, gc *gql.Client) error {
				list, err := posts.ByIDs(ctx, gc, in.IDs...)
				if err != nil {
					return err
				}
				found = found[:0]
				for _, p := range list {
					if p.IsAvailable() && (c.nsfw || !p.IsNsfw) {
						found = append(found, newPost(p, c.a.limits.BodyCut))
					}
				}
				return nil
			})
			if err != nil {
				return postsOut{}, err
			}
			return postsOut{Posts: append([]Post{}, found...)}, nil
		})
}

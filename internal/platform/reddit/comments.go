package reddit

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/CappyT/go-reddit/comments"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultMaxDepth = 3
	maxMaxDepth     = 8
)

var commentSorts = map[string]model.CommentSort{
	"confidence":    model.CommentSortConfidence,
	"top":           model.CommentSortTop,
	"new":           model.CommentSortNew,
	"old":           model.CommentSortOld,
	"controversial": model.CommentSortControversial,
	"qa":            model.CommentSortQA,
}

type commentsIn struct {
	Common
	PostID   string `json:"post_id" jsonschema:"post id, with or without the t3_ prefix"`
	Sort     string `json:"sort,omitempty" jsonschema:"comment sort; default is the post's suggested sort"`
	MaxDepth int    `json:"max_depth,omitempty" jsonschema:"levels of replies to keep, 1 is top-level comments only; default 3"`
}

type commentsOut struct {
	Comments []Comment `json:"comments"`
}

// commentsOutputSchema describes commentsOut by hand. Comment is recursive,
// and jsonschema-go refuses a cycle when it infers the schema.
func commentsOutputSchema() map[string]any {
	str := map[string]any{"type": "string"}
	integer := map[string]any{"type": "integer"}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"comments": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/comment"}},
		},
		"required": []string{"comments"},
		"$defs": map[string]any{
			"comment": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":             str,
					"author":         str,
					"created_at":     str,
					"score":          integer,
					"depth":          integer,
					"body":           str,
					"body_truncated": map[string]any{"type": "boolean"},
					"replies":        map[string]any{"type": "array", "items": map[string]any{"$ref": "#/$defs/comment"}},
				},
				"required": []string{"id", "author", "created_at", "score", "depth", "body", "body_truncated", "replies"},
			},
		},
	}
}

func (a *Adapter) commentsTool() server.Tool {
	return addTool(a, "reddit_get_comments",
		"Get the comment tree of a Reddit post. Comments past max_depth and \"load more\" stubs are dropped. A post that is NSFW (unless include_nsfw) fails with not_found.",
		func(tool *mcp.Tool) {
			s := schemaFor[commentsIn]()
			for _, name := range []string{"confidence", "top", "new", "old", "controversial", "qa"} {
				s.Properties["sort"].Enum = append(s.Properties["sort"].Enum, name)
			}
			s.Properties["max_depth"].Minimum = new(1.0)
			s.Properties["max_depth"].Maximum = new(float64(maxMaxDepth))
			s.Properties["max_depth"].Default = json.RawMessage(fmt.Sprint(defaultMaxDepth))
			tool.InputSchema = s
			tool.OutputSchema = commentsOutputSchema()
		},
		func(ctx context.Context, c *call, in commentsIn) (commentsOut, error) {
			sort := model.CommentSort("")
			if in.Sort != "" {
				var ok bool
				if sort, ok = commentSorts[in.Sort]; !ok {
					return commentsOut{}, tools.Invalid(fmt.Sprintf("sort %q is not a comment sort", in.Sort))
				}
			}
			maxDepth := in.MaxDepth
			if maxDepth == 0 {
				maxDepth = defaultMaxDepth
			}
			if maxDepth < 1 || maxDepth > maxMaxDepth {
				return commentsOut{}, tools.Invalid("max_depth must be 1 to 8")
			}
			id, err := posts.NormalizeID(in.PostID)
			if err != nil {
				return commentsOut{}, tools.Invalid(err.Error())
			}

			if !c.nsfw {
				err := c.do(ctx, "PostsByIds", func(ctx context.Context, gc *gql.Client) error {
					list, err := posts.ByIDs(ctx, gc, id)
					if err != nil {
						return err
					}
					if len(list) == 0 || !list[0].IsAvailable() {
						return &model.NotFoundError{Kind: "post", Name: id}
					}
					if list[0].IsNsfw {
						return &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("post %q not found", id)}
					}
					return nil
				})
				if err != nil {
					return commentsOut{}, err
				}
			}

			out := commentsOut{Comments: []Comment{}}
			err = c.do(ctx, "PostComments", func(ctx context.Context, gc *gql.Client) error {
				forest, err := comments.ForPost(ctx, gc, id, comments.Options{Sort: sort})
				if err != nil {
					return err
				}
				out.Comments = out.Comments[:0]
				for _, n := range comments.Nest(forest.Trees) {
					if cm, ok := newComment(n, c.a.limits.BodyCut, maxDepth); ok {
						out.Comments = append(out.Comments, cm)
					}
				}
				return nil
			})
			return out, err
		})
}

// liveComments fetches the comments of ids, keyed by id. Ids the server does
// not return, and deleted comments, are absent.
func liveComments(ctx context.Context, c *call, ids []string) (map[string]model.Comment, error) {
	full := make(map[string]model.Comment, len(ids))
	if len(ids) == 0 {
		return full, nil
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var got []model.Comment
	err := c.do(ctx, "LiveCommentsByIds", func(ctx context.Context, gc *gql.Client) (err error) {
		got, err = comments.ByIDs(ctx, gc, ids...)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, cm := range got {
		if cm.IsAvailable() {
			full[cm.ID] = cm
		}
	}
	return full, nil
}

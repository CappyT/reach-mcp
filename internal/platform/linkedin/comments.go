package linkedin

import (
	"cmp"
	"context"
	"fmt"

	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/social"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	commentsTool = "linkedin_get_comments"

	sortRelevance = "relevance"
	sortRecent    = "recent"
)

type commentsIn struct {
	Common
	Post      string `json:"post" jsonschema:"post URL, URN or activity id"`
	Sort      string `json:"sort,omitempty" jsonschema:"order of the comments; default relevance"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type commentsOut struct {
	Untrusted     bool      `json:"untrusted"`
	Comments      []Comment `json:"comments"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) commentsTool() server.Tool {
	return addTool(a, commentsTool, commentsDescription, map[string][]any{"sort": {sortRelevance, sortRecent}}, getComments)
}

func getComments(ctx context.Context, c *call, in commentsIn) (commentsOut, error) {
	urn, err := parsePost(in.Post)
	if err != nil {
		return commentsOut{}, err
	}
	sort := cmp.Or(in.Sort, sortRelevance)
	tok, err := readPageToken(in.PageToken, commentsTool, urn, sort)
	if err != nil {
		return commentsOut{}, err
	}
	if tok.Thread == "" {
		p, err := c.post(ctx, urn)
		if err != nil {
			return commentsOut{}, err
		}
		if p.SocialDetailURN == "" {
			return commentsOut{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("linkedin gives no comment thread for %s", urn)}
		}
		tok.Thread = p.SocialDetailURN
	}
	opts := social.CommentOptions{PageOptions: tok.options()}
	// Relevance is the default order of LinkedIn, so it sends none.
	if sort == sortRecent {
		opts.SortOrder = social.SortRecent
	}
	var page *social.CommentPage
	err = c.do(ctx, "social.Comments", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = social.New(gc).Comments(ctx, tok.Thread, opts)
		return err
	})
	if err != nil {
		return commentsOut{}, err
	}
	out := commentsOut{Untrusted: true, Comments: []Comment{}, NextPageToken: tok.next(page.Next)}
	for _, cm := range page.Comments {
		out.Comments = append(out.Comments, newComment(cm, c.a.limits.BodyCut))
	}
	return out, nil
}

package instagram

import (
	"cmp"
	"context"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/comments"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	commentsTool = "instagram_get_comments"

	sortPopular = "popular"
	sortRecent  = "recent"
)

type commentsIn struct {
	Common
	Post      string `json:"post" jsonschema:"permalink, shortcode or media id"`
	CommentID string `json:"comment_id,omitempty" jsonschema:"id of the comment whose replies to read; not with sort"`
	Sort      string `json:"sort,omitempty" jsonschema:"order of the comments; default popular"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type commentsOut struct {
	Untrusted bool      `json:"untrusted"`
	Comments  []Comment `json:"comments"`
	// CommentCount is on the first page of the comments of a post only.
	CommentCount  *int   `json:"comment_count,omitempty"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) commentsTool() server.Tool {
	return addTool(a, commentsTool, commentsDescription, map[string][]any{"sort": {sortPopular, sortRecent}}, getComments)
}

func getComments(ctx context.Context, c *call, in commentsIn) (commentsOut, error) {
	post, err := parsePost(in.Post)
	if err != nil {
		return commentsOut{}, err
	}
	if in.CommentID != "" {
		return getReplies(ctx, c, post, in)
	}
	sort := cmp.Or(in.Sort, sortPopular)
	tok, err := readPageToken(in.PageToken, commentsTool, post, sort)
	if err != nil {
		return commentsOut{}, err
	}
	var page *comments.Page
	err = c.do(ctx, "comments.List", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Comments().List(ctx, post, comments.Options{MinID: tok.MinID, MaxID: tok.MaxID, SortOrder: sort})
		return err
	})
	if err != nil {
		return commentsOut{}, err
	}
	out := commentsOut{Untrusted: true, Comments: newComments(page.Comments, c.a.limits.BodyCut)}
	out.NextPageToken = tok.next(cursor(page.HasMoreHeadloadComments, page.NextMinID), cursor(page.HasMoreComments, page.NextMaxID))
	if in.PageToken == "" {
		out.CommentCount = new(int(page.CommentCount))
	}
	return out, nil
}

func getReplies(ctx context.Context, c *call, post string, in commentsIn) (commentsOut, error) {
	switch {
	case in.Sort != "":
		return commentsOut{}, tools.Invalid("sort does not apply with comment_id")
	case !numeric.MatchString(in.CommentID):
		return commentsOut{}, tools.Invalid("comment_id is not a numeric id")
	}
	tok, err := readPageToken(in.PageToken, commentsTool, post, in.CommentID)
	if err != nil {
		return commentsOut{}, err
	}
	var page *comments.ReplyPage
	err = c.do(ctx, "comments.Replies", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Comments().Replies(ctx, post, in.CommentID, comments.Options{MinID: tok.MinID, MaxID: tok.MaxID})
		return err
	})
	if err != nil {
		return commentsOut{}, err
	}
	return commentsOut{
		Untrusted:     true,
		Comments:      newComments(page.Replies, c.a.limits.BodyCut),
		NextPageToken: tok.next(cursor(page.HasMoreHead, page.NextMinID), cursor(page.HasMoreTail, page.NextMaxID)),
	}, nil
}

// cursor returns id when there is more to read in its direction.
func cursor(more bool, id string) string {
	if !more {
		return ""
	}
	return id
}

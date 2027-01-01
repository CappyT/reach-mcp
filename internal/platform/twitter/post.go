package twitter

import (
	"cmp"
	"context"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/model"
	"github.com/CappyT/go-twitter/posts"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	repliesTool = "x_get_replies"

	sortRelevance = "relevance"
	sortRecent    = "recent"
	sortLikes     = "likes"
)

type postIn struct {
	Common
	Post string `json:"post" jsonschema:"URL or id of the post"`
}

type postOut struct {
	Untrusted bool `json:"untrusted"`
	Post
}

func (a *Adapter) postTool() server.Tool {
	return addTool(a, "x_get_post", postDescription, nil,
		func(ctx context.Context, c *call, in postIn) (postOut, error) {
			p, err := c.post(ctx, "post", in.Post)
			if err != nil {
				return postOut{}, err
			}
			return postOut{Untrusted: true, Post: newPost(*p, a.limits.BodyCut)}, nil
		})
}

// post reads the post that the argument arg names.
func (c *call) post(ctx context.Context, arg, ref string) (*model.Post, error) {
	id, err := parsePostID(arg, ref)
	if err != nil {
		return nil, err
	}
	return get(ctx, c, opPost, func(ctx context.Context, sess *gotwitter.Session) (*model.Post, error) {
		return sess.Posts().Get(ctx, id)
	})
}

func parsePostID(arg, ref string) (string, error) {
	id, err := model.ParsePostID(ref)
	if err != nil {
		return "", tools.Invalid(arg + " is not a post id or the URL of a post")
	}
	return id, nil
}

type repliesIn struct {
	Common
	Post      string `json:"post" jsonschema:"URL or id of the post"`
	Sort      string `json:"sort,omitempty" jsonschema:"order of the replies; default relevance"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token, or page_token of a cut thread, of an earlier call with the same arguments"`
}

type repliesOut struct {
	Untrusted bool `json:"untrusted"`
	// Ancestors are the posts that Post answers, the oldest first. They and Post
	// are on the first page only.
	Ancestors []Post `json:"ancestors,omitempty"`
	Post      *Post  `json:"post,omitempty"`
	Replies   []Post `json:"replies"`
	// CutThreads are the threads in Replies that X cut.
	CutThreads    []CutThread `json:"cut_threads,omitempty"`
	NextPageToken string      `json:"next_page_token,omitempty"`
}

// CutThread is a thread of replies that X cut.
type CutThread struct {
	// AfterID is the last post that the result holds of the thread.
	AfterID   string `json:"after_id,omitempty"`
	PageToken string `json:"page_token"`
}

var replyOrders = map[string]posts.ReplyOrder{sortRelevance: posts.Relevance, sortRecent: posts.Recency, sortLikes: posts.Likes}

func (a *Adapter) repliesTool() server.Tool {
	return addTool(a, repliesTool, repliesDescription,
		map[string][]any{"sort": {sortRelevance, sortRecent, sortLikes}},
		func(ctx context.Context, c *call, in repliesIn) (repliesOut, error) {
			id, err := parsePostID("post", in.Post)
			if err != nil {
				return repliesOut{}, err
			}
			sort := cmp.Or(in.Sort, sortRelevance)
			tok, err := readPageToken(in.PageToken, repliesTool, id, sort)
			if err != nil {
				return repliesOut{}, err
			}
			conv, err := get(ctx, c, opConversation, func(ctx context.Context, sess *gotwitter.Session) (*posts.Conversation, error) {
				return sess.Posts().Conversation(ctx, id, replyOrders[sort], model.PageOptions{Cursor: tok.Cursor})
			})
			if err != nil {
				return repliesOut{}, err
			}
			out := repliesOut{Untrusted: true, Replies: newPosts(conv.Replies, a.limits.BodyCut), NextPageToken: tok.next(conv.Next)}
			for _, thread := range conv.Threads {
				out.CutThreads = append(out.CutThreads, CutThread{AfterID: thread.After, PageToken: tok.next(thread.Next)})
			}
			if len(conv.Ancestors) > 0 {
				out.Ancestors = newPosts(conv.Ancestors, a.limits.BodyCut)
			}
			if conv.Post != nil {
				out.Post = new(newPost(*conv.Post, a.limits.BodyCut))
			}
			return out, nil
		})
}

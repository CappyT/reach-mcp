package linkedin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/CappyT/go-linkedin/feed"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/CappyT/go-linkedin/social"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	toolsetPublish = "publish"

	visibleAnyone      = "anyone"
	visibleConnections = "connections"

	maxPostText = 3000
	// quoteCut is how much of an existing text the Owner sees next to a write.
	quoteCut = 300

	postURLPrefix = "https://www.linkedin.com/feed/update/"
)

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec,
	describe func(ctx context.Context, c *call, in In) (string, error),
	h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddWriteTool(spec, a.limits.CallDeadline, a.mapWriteError,
		func(ctx context.Context, c server.Call, in In) (string, error) {
			return describe(ctx, &call{a: a, account: c.Account}, in)
		},
		func(ctx context.Context, c server.Call, in In) (Out, error) {
			return h(ctx, &call{a: a, account: c.Account}, in)
		})
}

// mapWriteError is mapError for a Write tool.
func (a *Adapter) mapWriteError(ctx context.Context, account string, err error) error {
	if rejected, ok := errors.AsType[*profile.RejectedError](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "linkedin did not save: " + rejected.Message, Err: err}
	}
	if ce, ok := errors.AsType[*callError](err); ok && writeOps[ce.op] {
		if ge, ok := errors.AsType[gql.GraphQLError](err); ok {
			return &tools.Error{Code: tools.CodeUpstream, Msg: fmt.Sprintf("linkedin refused: %s (status %d)", ge.Message, ge.Extensions.Status), Err: err}
		}
		if httpStatus(err) >= 500 {
			// The write may have happened: the frame says so for an unknown error.
			return nil
		}
	}
	return a.mapError(ctx, account, err)
}

// The go-linkedin functions that change something.
const (
	opSend          = "messaging.Send"
	opCreatePost    = "feed.CreatePost"
	opEditPost      = "feed.EditPost"
	opDeletePost    = "feed.DeletePost"
	opCreateComment = "social.CreateComment"
	opSetHeadline   = "profile.SetHeadline"
	opSetSummary    = "profile.SetSummary"
	opSaveForm      = "profile.SaveForm"
)

var writeOps = map[string]bool{
	opSend: true, opCreatePost: true, opEditPost: true, opDeletePost: true, opCreateComment: true, opSetHeadline: true, opSetSummary: true, opSaveForm: true,
}

// Written names what a Write tool created or changed.
type Written struct {
	URN string `json:"urn,omitempty"`
	URL string `json:"url,omitempty"`
}

type createPostIn struct {
	Common
	Text       string `json:"text,omitempty" jsonschema:"text of the post; a post without link and repost needs it"`
	Link       string `json:"link,omitempty" jsonschema:"web page to show as a preview below the text"`
	Repost     string `json:"repost,omitempty" jsonschema:"post URL, URN or activity id to repost; not with link"`
	Visibility string `json:"visibility,omitempty" jsonschema:"who sees the post; default anyone"`
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_create_post", Description: createPostDescription, Toolset: toolsetPublish,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[createPostIn]()
			s.Properties["visibility"].Enum = []any{visibleAnyone, visibleConnections}
			s.Properties["text"].MaxLength = new(maxPostText)
			tool.InputSchema = s
		},
	}, describeNewPost, createPost)
}

func describeNewPost(ctx context.Context, c *call, in createPostIn) (string, error) {
	switch {
	case strings.TrimSpace(in.Text) == "" && in.Link == "" && in.Repost == "":
		return "", tools.Invalid("give text, link or repost")
	case in.Link != "" && in.Repost != "":
		return "", tools.Invalid("a repost cannot carry a link")
	}
	what := "new post"
	if in.Repost != "" {
		p, err := c.repost(ctx, in.Repost)
		if err != nil {
			return "", err
		}
		what = "repost of " + describePost(p)
	}
	text := what + "\n\nVisible to: " + cmp.Or(in.Visibility, visibleAnyone)
	if in.Link != "" {
		text += "\nLink: " + in.Link
	}
	if in.Text != "" {
		text += "\n\n" + in.Text
	}
	return text, nil
}

func createPost(ctx context.Context, c *call, in createPostIn) (Written, error) {
	post := feed.PostInput{Text: in.Text, Link: in.Link, Visibility: feed.Anyone}
	if in.Visibility == visibleConnections {
		post.Visibility = feed.ConnectionsOnly
	}
	if in.Repost != "" {
		p, err := c.repost(ctx, in.Repost)
		if err != nil {
			return Written{}, err
		}
		post.ReshareOf = p.ShareURN
	}
	var created *feed.CreatedPost
	err := c.do(ctx, opCreatePost, func(ctx context.Context, gc *gql.Client) (err error) {
		created, err = feed.New(gc).CreatePost(ctx, post)
		return err
	})
	if err != nil {
		return Written{}, err
	}
	out := Written{URN: created.ShareURN}
	if out.URN != "" {
		out.URL = postURLPrefix + out.URN + "/"
	}
	return out, nil
}

// repost reads the post ref and fails when LinkedIn gives no share to repost.
func (c *call) repost(ctx context.Context, ref string) (*model.Post, error) {
	urn, err := parsePost(ref)
	if err != nil {
		return nil, err
	}
	p, err := c.post(ctx, urn)
	if err != nil {
		return nil, err
	}
	if p.ShareURN == "" {
		return nil, &tools.Error{Code: tools.CodeUnavailable, Msg: "linkedin gives no share urn for " + urn}
	}
	return p, nil
}

// ownPost reads the post ref and fails when the Account did not write it.
func (c *call) ownPost(ctx context.Context, ref string) (*model.Post, error) {
	p, err := c.repost(ctx, ref)
	if err != nil {
		return nil, err
	}
	own, err := c.member(ctx, "")
	if err != nil {
		return nil, err
	}
	if p.Author.ProfileID != own {
		return nil, tools.Invalid(fmt.Sprintf("the post belongs to %q, and account %q can change only its own", p.Author.Name, c.account))
	}
	return p, nil
}

type editPostIn struct {
	Common
	Post string `json:"post" jsonschema:"URL, URN or activity id of the Account's own post"`
	Text string `json:"text" jsonschema:"new text; it replaces the whole old one"`
}

func (a *Adapter) editPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_edit_post", Description: editPostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[editPostIn]()
			s.Properties["text"].MaxLength = new(maxPostText)
			tool.InputSchema = s
		},
	},
		func(ctx context.Context, c *call, in editPostIn) (string, error) {
			if strings.TrimSpace(in.Text) == "" {
				return "", tools.Invalid("text is empty")
			}
			p, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			b.WriteString("edit the post " + p.URL)
			server.DescribeChange(&b, "Text", p.Text, &in.Text)
			return b.String(), nil
		},
		func(ctx context.Context, c *call, in editPostIn) (Written, error) {
			p, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, opEditPost, func(ctx context.Context, gc *gql.Client) error {
				return feed.New(gc).EditPost(ctx, p.ShareURN, in.Text)
			})
			return Written{URN: p.URN, URL: p.URL}, err
		})
}

func (a *Adapter) deletePostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_delete_post", Description: deletePostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	},
		func(ctx context.Context, c *call, in postIn) (string, error) {
			p, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return "", err
			}
			return "delete the post " + describePost(p), nil
		},
		func(ctx context.Context, c *call, in postIn) (Written, error) {
			p, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, opDeletePost, func(ctx context.Context, gc *gql.Client) error {
				return feed.New(gc).DeletePost(ctx, p.ShareURN)
			})
			return Written{URN: p.URN}, err
		})
}

type createCommentIn struct {
	Common
	Post    string `json:"post" jsonschema:"post URL, URN or activity id"`
	Text    string `json:"text" jsonschema:"text of the comment"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"urn of the top-level comment to answer, from linkedin_get_comments"`
}

func (a *Adapter) createCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_create_comment", Description: createCommentDescription, Toolset: toolsetPublish,
	}, describeComment, createComment)
}

func describeComment(ctx context.Context, c *call, in createCommentIn) (string, error) {
	if strings.TrimSpace(in.Text) == "" {
		return "", tools.Invalid("text is empty")
	}
	p, err := c.commentTarget(ctx, in)
	if err != nil {
		return "", err
	}
	target := "comment on the post " + describePost(p)
	if in.ReplyTo != "" {
		quoted, err := c.quoteComment(ctx, p, in.ReplyTo)
		if err != nil {
			return "", err
		}
		target = fmt.Sprintf("reply to %s\n\nPost: %s", quoted, describePost(p))
	}
	return target + "\n\nComment:\n" + in.Text, nil
}

// commentTarget reads the post of in. It fails when reply_to is a comment of
// another post, because the Owner approves a reply below this one.
func (c *call) commentTarget(ctx context.Context, in createCommentIn) (*model.Post, error) {
	urn, err := parsePost(in.Post)
	if err != nil {
		return nil, err
	}
	p, err := c.post(ctx, urn)
	if err != nil {
		return nil, err
	}
	if p.SocialDetailURN == "" {
		return nil, &tools.Error{Code: tools.CodeUnavailable, Msg: "linkedin gives no comment thread for " + urn}
	}
	if in.ReplyTo == "" {
		return p, nil
	}
	rest, ok := strings.CutPrefix(in.ReplyTo, "urn:li:comment:(")
	thread, _, sep := strings.Cut(rest, ",")
	if !ok || !sep {
		return nil, tools.Invalid("reply_to is not a comment urn from " + commentsTool)
	}
	if !strings.HasPrefix(thread, "urn:li:") {
		thread = "urn:li:" + thread
	}
	if !strings.HasPrefix(p.SocialDetailURN, "urn:li:fsd_socialDetail:("+thread+",") {
		return nil, tools.Invalid("reply_to is not a comment of this post")
	}
	return p, nil
}

// quoteComment describes the comment urn of the post p. LinkedIn has no read of
// one comment, so a comment outside the first page shows its urn only.
func (c *call) quoteComment(ctx context.Context, p *model.Post, urn string) (string, error) {
	var page *social.CommentPage
	err := c.do(ctx, "social.Comments", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = social.New(gc).Comments(ctx, p.SocialDetailURN, social.CommentOptions{PageOptions: pageToken{}.options()})
		return err
	})
	if err != nil {
		return "", err
	}
	for _, cm := range page.Comments {
		if cm.URN == urn {
			return fmt.Sprintf("the comment of %s\n%s", cm.Author.Name, quote(cm.Text)), nil
		}
		if slices.ContainsFunc(cm.Replies, func(r social.Comment) bool { return r.URN == urn }) {
			return "", tools.Invalid("reply_to is a reply: answer its top-level comment " + cm.URN)
		}
	}
	return "the comment " + urn, nil
}

func createComment(ctx context.Context, c *call, in createCommentIn) (Written, error) {
	p, err := c.commentTarget(ctx, in)
	if err != nil {
		return Written{}, err
	}
	var created *social.Comment
	err = c.do(ctx, opCreateComment, func(ctx context.Context, gc *gql.Client) (err error) {
		created, err = social.New(gc).CreateComment(ctx, social.CommentInput{On: cmp.Or(in.ReplyTo, p.SocialDetailURN), Text: in.Text})
		return err
	})
	if err != nil {
		return Written{}, err
	}
	return Written{URN: created.URN, URL: cmp.Or(created.URL, p.URL)}, nil
}

type updateProfileIn struct {
	Common
	Headline *string `json:"headline,omitempty" jsonschema:"new headline"`
	About    *string `json:"about,omitempty" jsonschema:"new About text; it replaces the whole old one, and an empty one removes it"`
}

type updateProfileOut struct {
	URL string `json:"url"`
}

func (a *Adapter) updateProfileTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_update_profile", Description: updateProfileDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, describeProfileUpdate, updateProfile)
}

func describeProfileUpdate(ctx context.Context, c *call, in updateProfileIn) (string, error) {
	switch {
	case in.Headline == nil && in.About == nil:
		return "", tools.Invalid("give headline, about, or both")
	case in.Headline != nil && strings.TrimSpace(*in.Headline) == "":
		return "", tools.Invalid("headline is empty")
	}
	p, err := c.ownProfile(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("edit the profile " + p.URL)
	server.DescribeChange(&b, "Headline", p.Headline, in.Headline)
	server.DescribeChange(&b, "About", p.Summary, in.About)
	return b.String(), nil
}

func updateProfile(ctx context.Context, c *call, in updateProfileIn) (updateProfileOut, error) {
	p, err := c.ownProfile(ctx)
	if err != nil {
		return updateProfileOut{}, err
	}
	if in.Headline != nil {
		err := c.do(ctx, opSetHeadline, func(ctx context.Context, gc *gql.Client) error {
			return profile.New(gc).SetHeadline(ctx, *in.Headline)
		})
		if err != nil {
			return updateProfileOut{}, err
		}
	}
	if in.About != nil {
		err := c.do(ctx, opSetSummary, func(ctx context.Context, gc *gql.Client) error {
			return profile.New(gc).SetSummary(ctx, *in.About)
		})
		if err != nil && in.Headline != nil {
			return updateProfileOut{}, &tools.Error{Code: tools.CodeUpstream, Msg: "the headline is saved, and the save of the About text failed: read the profile before a retry", Err: err}
		}
		if err != nil {
			return updateProfileOut{}, err
		}
	}
	return updateProfileOut{URL: p.URL}, nil
}

func (c *call) ownProfile(ctx context.Context) (*profile.Profile, error) {
	own, err := c.member(ctx, "")
	if err != nil {
		return nil, err
	}
	return c.profile(ctx, own)
}

func describePost(p *model.Post) string {
	out := fmt.Sprintf("%s of %s", p.URL, p.Author.Name)
	if p.Text != "" {
		out += "\n" + quote(p.Text)
	}
	return out
}

func quote(text string) string {
	text, cut := tools.Cut(text, quoteCut)
	if cut {
		text += " ..."
	}
	return "> " + strings.ReplaceAll(text, "\n", "\n> ")
}

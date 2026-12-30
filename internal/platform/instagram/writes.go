package instagram

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/accounts"
	"github.com/CappyT/go-instagram/api"
	"github.com/CappyT/go-instagram/comments"
	"github.com/CappyT/go-instagram/direct"
	"github.com/CappyT/go-instagram/model"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	toolsetPublish = "publish"

	// uploadDeadline replaces the call deadline for a tool that moves pictures.
	uploadDeadline = 2 * time.Minute

	maxPictures = 10
	maxCaption  = 2200
	// quoteCut is how much of an existing text the Owner sees next to a write.
	quoteCut = 300
)

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, deadline time.Duration,
	describe func(ctx context.Context, c *call, in In) (string, error),
	h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddWriteTool(spec, deadline, a.mapWriteError,
		func(ctx context.Context, c server.Call, in In) (string, error) {
			return describe(ctx, &call{a: a, account: c.Account}, in)
		},
		func(ctx context.Context, c server.Call, in In) (Out, error) {
			return h(ctx, &call{a: a, account: c.Account}, in)
		})
}

// mapWriteError is mapError with the reason that Instagram gives for refusing a
// write.
func (a *Adapter) mapWriteError(ctx context.Context, account string, err error) error {
	if refused, ok := errors.AsType[*direct.RefusedError](err); ok {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "instagram refused the message: " + refused.Message, Err: err}
	}
	if ce, ok := errors.AsType[*callError](err); ok && writeOps[ce.op] && httpStatus(err) >= 500 {
		// The write may have happened: the frame says so for an unknown error.
		return nil
	}
	if apiErr, ok := errors.AsType[*api.Error](err); ok && apiErr.Envelope.Message != "" &&
		!errors.Is(err, api.ErrNotFound) && !errors.Is(err, api.ErrPrivate) {
		return &tools.Error{Code: tools.CodeUpstream, Msg: "instagram refused: " + apiErr.Envelope.Message, Err: err}
	}
	return a.mapError(ctx, account, err)
}

// The go-instagram functions that change something.
const (
	opSend          = "direct.SendText"
	opPublish       = "upload.Publish"
	opEditCaption   = "media.EditCaption"
	opDeletePost    = "media.Delete"
	opCreateComment = "comments.Add"
	opEditProfile   = "accounts.EditProfile"
)

var writeOps = map[string]bool{
	opSend: true, opPublish: true, opEditCaption: true, opDeletePost: true, opCreateComment: true, opEditProfile: true,
}

// Written names what a Write tool created or changed.
type Written struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

type createPostIn struct {
	Common
	ImageURLs []string `json:"image_urls" jsonschema:"public https URLs of the pictures, JPEG or PNG, in order"`
	Caption   string   `json:"caption,omitempty" jsonschema:"caption of the post"`
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_create_post", Description: createPostDescription, Toolset: toolsetPublish,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[createPostIn]()
			s.Properties["image_urls"].MinItems = new(1)
			s.Properties["image_urls"].MaxItems = new(maxPictures)
			s.Properties["caption"].MaxLength = new(maxCaption)
			tool.InputSchema = s
		},
	}, uploadDeadline,
		func(ctx context.Context, c *call, in createPostIn) (string, error) {
			var b strings.Builder
			fmt.Fprintf(&b, "new post with %d picture(s)\n", len(in.ImageURLs))
			for _, u := range in.ImageURLs {
				img, err := c.a.fetchImage(ctx, u)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&b, "\n%s (%dx%d)", u, img.Width, img.Height)
			}
			if in.Caption != "" {
				b.WriteString("\n\n" + in.Caption)
			}
			return b.String(), nil
		},
		func(ctx context.Context, c *call, in createPostIn) (Written, error) {
			var pictures [][]byte
			for _, u := range in.ImageURLs {
				img, err := c.a.fetchImage(ctx, u)
				if err != nil {
					return Written{}, err
				}
				pictures = append(pictures, img.JPEG)
			}
			var m *model.Media
			err := c.do(ctx, opPublish, func(ctx context.Context, sess *goinstagram.Session) (err error) {
				if len(pictures) == 1 {
					m, err = sess.Upload().PublishPhoto(ctx, pictures[0], in.Caption)
				} else {
					m, err = sess.Upload().PublishCarousel(ctx, pictures, in.Caption)
				}
				return err
			})
			if err != nil {
				return Written{}, err
			}
			return Written{ID: m.PK.String(), URL: postURL(*m)}, nil
		})
}

type editPostIn struct {
	Common
	Post    string `json:"post" jsonschema:"permalink, shortcode or media id of the Account's own post"`
	Caption string `json:"caption" jsonschema:"new caption; it replaces the whole old one, and an empty one removes it"`
}

func (a *Adapter) editPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_edit_post", Description: editPostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[editPostIn]()
			s.Properties["caption"].MaxLength = new(maxCaption)
			tool.InputSchema = s
		},
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in editPostIn) (string, error) {
			m, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			b.WriteString("edit the post " + postURL(*m))
			server.DescribeChange(&b, "Caption", caption(m), &in.Caption)
			return b.String(), nil
		},
		func(ctx context.Context, c *call, in editPostIn) (Written, error) {
			m, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, opEditCaption, func(ctx context.Context, sess *goinstagram.Session) error {
				return sess.Media().EditCaption(ctx, m.ID, in.Caption)
			})
			return Written{ID: m.PK.String(), URL: postURL(*m)}, err
		})
}

func (a *Adapter) deletePostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_delete_post", Description: deletePostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in postIn) (string, error) {
			m, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return "", err
			}
			return "delete the post " + describePost(m), nil
		},
		func(ctx context.Context, c *call, in postIn) (Written, error) {
			m, err := c.ownPost(ctx, in.Post)
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, opDeletePost, func(ctx context.Context, sess *goinstagram.Session) error {
				return sess.Media().Delete(ctx, m.ID)
			})
			return Written{ID: m.PK.String()}, err
		})
}

type createCommentIn struct {
	Common
	Post    string `json:"post" jsonschema:"permalink, shortcode or media id"`
	Text    string `json:"text" jsonschema:"text of the comment"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"id of the comment to answer"`
}

func (a *Adapter) createCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_create_comment", Description: createCommentDescription, Toolset: toolsetPublish,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in createCommentIn) (string, error) {
			if strings.TrimSpace(in.Text) == "" {
				return "", tools.Invalid("text is empty")
			}
			if in.ReplyTo != "" && !numeric.MatchString(in.ReplyTo) {
				return "", tools.Invalid("reply_to is not a numeric id")
			}
			m, err := c.post(ctx, in.Post)
			if err != nil {
				return "", err
			}
			target := "comment on the post " + describePost(m)
			if in.ReplyTo != "" {
				parent, err := c.comment(ctx, m, in.ReplyTo)
				if err != nil {
					return "", err
				}
				target = fmt.Sprintf("reply to the comment of %s on the post %s\n%s", newAuthor(parent.User).Username, postURL(*m), quote(parent.Text))
			}
			return target + "\n\nComment:\n" + in.Text, nil
		},
		func(ctx context.Context, c *call, in createCommentIn) (Written, error) {
			m, err := c.post(ctx, in.Post)
			if err != nil {
				return Written{}, err
			}
			var cm *model.Comment
			err = c.do(ctx, opCreateComment, func(ctx context.Context, sess *goinstagram.Session) (err error) {
				cm, err = sess.Comments().Add(ctx, m.ID, in.Text, comments.AddOptions{ReplyTo: in.ReplyTo})
				return err
			})
			if err != nil {
				return Written{}, err
			}
			if cm == nil {
				return Written{}, &tools.Error{Code: tools.CodeUpstream, Msg: "instagram accepted the comment and sent no comment back"}
			}
			return Written{ID: cm.PK.String(), URL: postURL(*m)}, nil
		})
}

// comment reads the comment id of the post m.
func (c *call) comment(ctx context.Context, m *model.Media, id string) (*model.Comment, error) {
	var page *comments.ReplyPage
	err := c.do(ctx, "comments.Replies", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Comments().Replies(ctx, m.PK.String(), id, comments.Options{})
		return err
	})
	if err != nil {
		return nil, err
	}
	if page.Parent == nil {
		return nil, &tools.Error{Code: tools.CodeNotFound, Msg: "instagram does not show the comment " + id}
	}
	return page.Parent, nil
}

type updateProfileIn struct {
	Common
	Name *string `json:"name,omitempty" jsonschema:"new name; the username cannot change here"`
	Bio  *string `json:"bio,omitempty" jsonschema:"new bio; it replaces the whole old one, and an empty one removes it"`
}

type updateProfileOut struct {
	Name string `json:"name"`
	Bio  string `json:"bio"`
}

func (a *Adapter) updateProfileTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_update_profile", Description: updateProfileDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in updateProfileIn) (string, error) {
			if in.Name == nil && in.Bio == nil {
				return "", tools.Invalid("give name, bio, or both")
			}
			id, err := c.ownID(ctx)
			if err != nil {
				return "", err
			}
			u, err := c.profile(ctx, id)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			b.WriteString("edit the profile " + profileURL(u.Username))
			server.DescribeChange(&b, "Name", u.FullName, in.Name)
			server.DescribeChange(&b, "Bio", u.Biography, in.Bio)
			return b.String(), nil
		},
		func(ctx context.Context, c *call, in updateProfileIn) (updateProfileOut, error) {
			var u *model.User
			err := c.do(ctx, opEditProfile, func(ctx context.Context, sess *goinstagram.Session) (err error) {
				if in.Name == nil {
					u, err = sess.Accounts().SetBiography(ctx, *in.Bio)
				} else {
					u, err = sess.Accounts().EditProfile(ctx, accounts.EditProfileOptions{FullName: in.Name, Biography: in.Bio})
				}
				return err
			})
			if err != nil {
				return updateProfileOut{}, err
			}
			if u == nil {
				return updateProfileOut{}, &tools.Error{Code: tools.CodeUpstream, Msg: "instagram accepted the edit and sent no profile back"}
			}
			return updateProfileOut{Name: u.FullName, Bio: u.Biography}, nil
		})
}

// ownPost reads the post ref and fails when the Account did not write it.
func (c *call) ownPost(ctx context.Context, ref string) (*model.Media, error) {
	m, err := c.post(ctx, ref)
	if err != nil {
		return nil, err
	}
	own, err := c.ownID(ctx)
	if err != nil {
		return nil, err
	}
	if m.User == nil || m.User.UserID().String() != own {
		return nil, tools.Invalid(fmt.Sprintf("the post belongs to %q, and account %q can change only its own", newAuthor(m.User).Username, c.account))
	}
	return m, nil
}

func caption(m *model.Media) string {
	if m.Caption == nil {
		return ""
	}
	return m.Caption.Text
}

func describePost(m *model.Media) string {
	out := fmt.Sprintf("%s of %s", postURL(*m), newAuthor(m.User).Username)
	if text := caption(m); text != "" {
		out += "\n" + quote(text)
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

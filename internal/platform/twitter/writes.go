package twitter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/api"
	"github.com/CappyT/go-twitter/model"
	"github.com/CappyT/go-twitter/posts"
	"github.com/CappyT/go-twitter/users"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

const (
	toolsetPublish = "publish"

	// uploadDeadline replaces the call deadline for a tool that moves pictures.
	uploadDeadline = 2 * time.Minute

	// quoteCut is how much of an existing text the Owner sees next to a write.
	quoteCut = 300

	premiumNote = "above 280 characters X wants Premium"
)

// pin is the target that the Owner approved. A handle can get another owner before
// the write, and the address of a picture can serve another one.
type pin struct {
	// Account is the user id of the Account.
	Account string `json:"account"`
	// A message goes to the user To or to the chat Chat.
	To      string   `json:"to,omitempty"`
	Chat    string   `json:"chat,omitempty"`
	Group   bool     `json:"group,omitzero"`
	Members []string `json:"members,omitempty"`
	// Post is the post to repost or to delete, and RepostOf the original when Post
	// is a repost.
	Post     postPin `json:"post,omitzero"`
	RepostOf postPin `json:"repost_of,omitzero"`
	ReplyTo  postPin `json:"reply_to,omitzero"`
	Quote    postPin `json:"quote,omitzero"`
	// Pictures holds the digests of the pictures, in order.
	Pictures []string `json:"pictures,omitempty"`
	// Old is the digest of the texts that an edit replaces.
	Old string `json:"old,omitempty"`
}

type postPin struct {
	ID     string `json:"id"`
	Author string `json:"author,omitempty"`
}

func pinPost(p *model.Post) postPin { return postPin{ID: p.ID, Author: p.Author.ID} }

// pinTarget pins the post of a tool that changes one.
func pinTarget(p *model.Post) pin {
	out := pin{Post: pinPost(p)}
	if p.RepostOf != nil {
		out.RepostOf = pinPost(p.RepostOf)
	}
	return out
}

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe. h acts on the pin and never looks up an argument, and its requests fail
// when the Account belongs to another user than the one of the pin.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, deadline time.Duration,
	describe func(ctx context.Context, c *call, in In) (string, pin, error),
	h func(ctx context.Context, c *call, in In, p pin) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	return server.AddPinnedWriteTool(spec, deadline, a.mapWriteError,
		func(ctx context.Context, c server.Call, in In) (string, pin, error) {
			text, p, err := describe(ctx, &call{a: a, account: c.Account}, in)
			if err != nil {
				return "", pin{}, err
			}
			sess, err := a.sessions.session(ctx, c.Account)
			if err != nil {
				return "", pin{}, err
			}
			p.Account = sess.UserID()
			return text, p, nil
		},
		func(ctx context.Context, c server.Call, in In, p pin) (Out, error) {
			return h(ctx, &call{a: a, account: c.Account, owner: p.Account}, in, p)
		})
}

// Written names what a Write tool created or changed.
type Written struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

type createPostIn struct {
	Common
	Text      string   `json:"text,omitempty" jsonschema:"text of the post"`
	ReplyTo   string   `json:"reply_to,omitempty" jsonschema:"URL or id of the post to answer"`
	Quote     string   `json:"quote,omitempty" jsonschema:"URL or id of the post to quote"`
	ImageURLs []string `json:"image_urls,omitempty" jsonschema:"public https URLs of the pictures, JPEG or PNG, in order"`
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "x_create_post", Description: createPostDescription, Toolset: toolsetPublish,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[createPostIn]()
			s.Properties["image_urls"].MaxItems = new(posts.MaxImages)
			tool.InputSchema = s
		},
	}, uploadDeadline, describeNewPost, createPost)
}

func describeNewPost(ctx context.Context, c *call, in createPostIn) (string, pin, error) {
	if strings.TrimSpace(in.Text) == "" && len(in.ImageURLs) == 0 {
		return "", pin{}, tools.Invalid("give text, image_urls, or both")
	}
	var out pin
	var b strings.Builder
	b.WriteString("new post")
	for _, target := range []struct {
		arg, ref, verb string
		pin            *postPin
	}{
		{"reply_to", in.ReplyTo, "in reply to", &out.ReplyTo}, {"quote", in.Quote, "that quotes", &out.Quote},
	} {
		if target.ref == "" {
			continue
		}
		p, err := c.post(ctx, target.arg, target.ref)
		if err != nil {
			return "", pin{}, err
		}
		*target.pin = pinPost(p)
		fmt.Fprintf(&b, "\n%s %s\n", target.verb, describePost(p))
	}
	if len(in.ImageURLs) > 0 {
		fmt.Fprintf(&b, "\nwith %d picture(s)", len(in.ImageURLs))
	}
	for _, u := range in.ImageURLs {
		img, err := c.picture(ctx, u)
		if err != nil {
			return "", pin{}, err
		}
		out.Pictures = append(out.Pictures, server.PinPicture(ctx, img.JPEG))
		fmt.Fprintf(&b, "\n%q (%dx%d)", u, img.Width, img.Height)
	}
	if w := posts.Weight(in.Text); w > posts.MaxWeight {
		fmt.Fprintf(&b, "\nlong post: %d characters as X counts them, %s", w, premiumNote)
	}
	if in.Text != "" {
		b.WriteString("\n\nText:\n" + in.Text)
	}
	return b.String(), out, nil
}

func createPost(ctx context.Context, c *call, in createPostIn, p pin) (Written, error) {
	var pictures []posts.Image
	for i, u := range in.ImageURLs {
		img, err := c.picture(ctx, u)
		if err != nil {
			return Written{}, err
		}
		if err := server.CheckPicture(p.Pictures[i], img.JPEG); err != nil {
			return Written{}, err
		}
		pictures = append(pictures, posts.Image{Data: img.JPEG})
	}
	created, err := get(ctx, c, opPublish, func(ctx context.Context, sess *gotwitter.Session) (*model.Post, error) {
		return sess.Posts().Create(ctx, posts.NewPost{Text: in.Text, ReplyTo: p.ReplyTo.ID, Quote: p.Quote.ID, Images: pictures})
	})
	if w := posts.Weight(in.Text); w > posts.MaxWeight && errors.Is(err, api.ErrForbidden) && !errors.Is(err, api.ErrNotSent) {
		return Written{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("x refused the post, which has %d characters as X counts them: %s", w, premiumNote), Err: err}
	}
	if err != nil {
		return Written{}, err
	}
	return Written{ID: created.ID, URL: created.URL}, nil
}

// picture downloads the picture at url and checks the size that X takes.
func (c *call) picture(ctx context.Context, url string) (*webimage.Image, error) {
	img, err := c.a.fetchImage(ctx, url)
	if err != nil {
		return nil, err
	}
	if len(img.JPEG) > posts.MaxImageBytes {
		return nil, tools.Invalid(fmt.Sprintf("the picture %s has %d bytes as JPEG, and x takes at most %d", url, len(img.JPEG), posts.MaxImageBytes))
	}
	return img, nil
}

func (a *Adapter) repostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "x_repost", Description: repostDescription, Toolset: toolsetPublish, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in postIn) (string, pin, error) {
			p, err := c.post(ctx, "post", in.Post)
			if err != nil {
				return "", pin{}, err
			}
			if p.Reposted {
				return "", pin{}, tools.Invalid("the Account already reposted this post")
			}
			return "repost " + describePost(p), pinTarget(p), nil
		},
		func(ctx context.Context, c *call, _ postIn, p pin) (Written, error) {
			return c.change(ctx, opRepost, p.Post.ID, (*posts.Client).Repost)
		})
}

func (a *Adapter) deletePostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "x_delete_post", Description: deletePostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in postIn) (string, pin, error) {
			sess, err := a.sessions.session(ctx, c.account)
			if err != nil {
				return "", pin{}, err
			}
			p, err := c.post(ctx, "post", in.Post)
			if err != nil {
				return "", pin{}, err
			}
			if p.Author.ID != sess.UserID() {
				return "", pin{}, tools.Invalid(fmt.Sprintf("the post belongs to %s, and account %q can delete only its own", person(p.Author), c.account))
			}
			return "delete the post " + describePost(p), pinTarget(p), nil
		},
		func(ctx context.Context, c *call, _ postIn, p pin) (Written, error) {
			return c.change(ctx, opDeletePost, p.Post.ID, (*posts.Client).Delete)
		})
}

// change runs write, a go-twitter function that takes one post.
func (c *call) change(ctx context.Context, op, id string, write func(*posts.Client, context.Context, string) error) (Written, error) {
	err := c.do(ctx, op, func(ctx context.Context, sess *gotwitter.Session) error {
		return write(sess.Posts(), ctx, id)
	})
	return Written{ID: id}, err
}

type updateProfileIn struct {
	Common
	Name *string `json:"name,omitempty" jsonschema:"new name; the handle cannot change here"`
	Bio  *string `json:"bio,omitempty" jsonschema:"new bio; it replaces the whole old one, and an empty one removes it"`
}

type updateProfileOut struct {
	Name string `json:"name"`
	Bio  string `json:"bio"`
}

func (in updateProfileIn) changes(u *model.User) server.Changes {
	return server.Changes{{Label: "Name", Old: u.Name, New: in.Name}, {Label: "Bio", Old: u.Bio, New: in.Bio}}
}

func (a *Adapter) updateProfileTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "x_update_profile", Description: updateProfileDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
		Shape: func(tool *mcp.Tool) {
			s := server.SchemaFor[updateProfileIn]()
			s.Properties["name"].MinLength = new(1)
			s.Properties["name"].MaxLength = new(users.MaxName)
			s.Properties["bio"].MaxLength = new(users.MaxBio)
			tool.InputSchema = s
		},
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in updateProfileIn) (string, pin, error) {
			if in.Name == nil && in.Bio == nil {
				return "", pin{}, tools.Invalid("give name, bio, or both")
			}
			u, err := c.self(ctx)
			if err != nil {
				return "", pin{}, err
			}
			changes := in.changes(u)
			return "edit the profile " + profileURL(u.Handle) + changes.String(), pin{Old: changes.Pin()}, nil
		},
		func(ctx context.Context, c *call, in updateProfileIn, p pin) (updateProfileOut, error) {
			err := server.CheckOld(p.Old, "profile", func() (server.Changes, error) {
				now, err := c.self(ctx)
				if err != nil {
					return nil, err
				}
				return in.changes(now), nil
			})
			if err != nil {
				return updateProfileOut{}, err
			}
			u, err := get(ctx, c, opEditProfile, func(ctx context.Context, sess *gotwitter.Session) (*model.User, error) {
				return sess.Users().EditProfile(ctx, users.ProfileEdit{Name: in.Name, Bio: in.Bio})
			})
			if err != nil {
				return updateProfileOut{}, err
			}
			return updateProfileOut{Name: u.Name, Bio: u.Bio}, nil
		})
}

// describePost names a post for the Owner. A repost stands for the original,
// which is what X then changes or shows.
func describePost(p *model.Post) string {
	if p.RepostOf != nil {
		return fmt.Sprintf("%s, a repost by %s of %s", postURL(p), person(p.Author), describePost(p.RepostOf))
	}
	if hidden := unavailable(*p); hidden != "" {
		return postURL(p) + "\n" + tools.Quote(hidden, quoteCut)
	}
	out := fmt.Sprintf("%s by %s", postURL(p), person(p.Author))
	if p.Text != "" {
		out += "\n" + tools.Quote(p.Text, quoteCut)
	}
	if len(p.Media) > 0 {
		out += fmt.Sprintf("\n(%d picture(s) or video(s))", len(p.Media))
	}
	return out
}

func postURL(p *model.Post) string {
	return cmp.Or(p.URL, "https://x.com/i/status/"+p.ID)
}

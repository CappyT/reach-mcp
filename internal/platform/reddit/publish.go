package reddit

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/CappyT/go-reddit/comments"
	"github.com/CappyT/go-reddit/flair"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	toolsetPublish = "publish"
	maxTitle       = 300
	// quoteCut is how much of an existing text the Owner sees next to a write.
	quoteCut = 300
)

// WriteCommon holds the argument every Reddit Write tool takes.
type WriteCommon struct {
	Account string `json:"account,omitempty" jsonschema:"Reddit Account to act as; defaults to the Client's default Account"`
}

// AccountName gives the account argument to the shared tool frame.
func (c WriteCommon) AccountName() string { return c.Account }

// pin is the target that the Owner approved. A username can get another owner
// before the write, and the text of a flair another id.
type pin struct {
	// User or Conversation receives a message.
	User         string `json:"user,omitempty"`
	Conversation string `json:"conversation,omitempty"`
	// Subreddit and Flair are the name and the flair id of a new post. Subreddit
	// is empty for a post on the profile.
	Subreddit string `json:"subreddit,omitempty"`
	Flair     string `json:"flair,omitempty"`
	// Thing is the post or comment to answer, edit or delete, and URL its link.
	Thing string `json:"thing,omitempty"`
	URL   string `json:"url,omitempty"`
	// Profile is the id of the profile to edit.
	Profile string `json:"profile,omitempty"`
	// Old is the digest of the texts that an edit replaces.
	Old string `json:"old,omitempty"`
}

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe. h acts on the pin and never looks up what the arguments name.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec,
	describe func(ctx context.Context, c *call, in In) (string, pin, error),
	h func(ctx context.Context, c *call, in In, p pin) (Out, error)) server.Tool {
	spec.Platform, spec.Logger = platform, a.logger
	newCall := func(c server.Call) *call { return &call{a: a, account: c.Account, nsfw: true} }
	return server.AddPinnedWriteTool(spec, a.limits.CallDeadline, a.mapError,
		func(ctx context.Context, c server.Call, in In) (string, pin, error) {
			return describe(ctx, newCall(c), in)
		},
		func(ctx context.Context, c server.Call, in In, p pin) (Out, error) { return h(ctx, newCall(c), in, p) })
}

type createPostIn struct {
	WriteCommon
	Subreddit string `json:"subreddit,omitempty" jsonschema:"subreddit name, with or without the r/ prefix; leave it out to post on the Account's own profile"`
	Title     string `json:"title" jsonschema:"title of the post"`
	Body      string `json:"body,omitempty" jsonschema:"text of the post, in Markdown; not with url"`
	URL       string `json:"url,omitempty" jsonschema:"http or https target of a link post; not with body"`
	Flair     string `json:"flair,omitempty" jsonschema:"text of one of the subreddit's post flairs"`
	NSFW      bool   `json:"nsfw,omitempty" jsonschema:"mark the post as NSFW"`
	Spoiler   bool   `json:"spoiler,omitempty" jsonschema:"mark the post as a spoiler"`
}

// Written names what a Write tool created or changed.
type Written struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_create_post",
		Description: "Publish a text or link post in a subreddit or on the Account's own profile. Read the rules with reddit_get_subreddit and the limits with reddit_get_post_requirements first.",
		Toolset:     toolsetPublish,
		Shape: func(tool *mcp.Tool) {
			s := schemaFor[createPostIn]()
			s.Properties["title"].MinLength = new(1)
			s.Properties["title"].MaxLength = new(maxTitle)
			tool.InputSchema = s
		},
	}, describePost, createPost)
}

func describePost(ctx context.Context, c *call, in createPostIn) (string, pin, error) {
	if err := in.check(); err != nil {
		return "", pin{}, err
	}
	var p pin
	target := "the profile u/" + c.account
	if in.Subreddit != "" {
		sub, err := c.subreddit(ctx, in.Subreddit)
		if err != nil {
			return "", pin{}, err
		}
		target, p.Subreddit = "r/"+sub.Name, sub.Name
	}
	if in.Flair != "" {
		var err error
		if p.Flair, err = c.flair(ctx, p.Subreddit, in.Flair); err != nil {
			return "", pin{}, err
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "new post on %s\n\nTitle: %q", target, in.Title)
	for _, f := range []struct{ label, value string }{{"Link", in.URL}, {"Flair", in.Flair}} {
		if f.value != "" {
			fmt.Fprintf(&b, "\n%s: %q", f.label, f.value)
		}
	}
	if in.NSFW {
		b.WriteString("\nMarked NSFW")
	}
	if in.Spoiler {
		b.WriteString("\nMarked as a spoiler")
	}
	if in.Body != "" {
		b.WriteString("\n\n" + in.Body)
	}
	return b.String(), p, nil
}

func createPost(ctx context.Context, c *call, in createPostIn, p pin) (Written, error) {
	req := posts.SubmitRequest{Title: in.Title, Markdown: in.Body, URL: in.URL, NSFW: in.NSFW, Spoiler: in.Spoiler}
	if p.Flair != "" {
		req.Flair = &posts.Flair{ID: p.Flair}
	}
	var created *model.Post
	err := c.do(ctx, "CreatePost", func(ctx context.Context, gc *gql.Client) (err error) {
		if in.Subreddit == "" {
			created, err = posts.SubmitProfile(ctx, gc, req)
		} else {
			created, err = posts.Submit(ctx, gc, p.Subreddit, req)
		}
		return err
	})
	if err != nil {
		return Written{}, err
	}
	return Written{ID: created.ID, URL: "https://www.reddit.com/comments/" + strings.TrimPrefix(created.ID, "t3_")}, nil
}

func (in createPostIn) check() error {
	if strings.TrimSpace(in.Title) == "" {
		return tools.Invalid("title is empty")
	}
	if in.Body != "" && in.URL != "" {
		return tools.Invalid("a post takes a body or a url, and this one has both")
	}
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			return tools.Invalid("url is not an http or https URL")
		}
	}
	if in.Flair != "" && in.Subreddit == "" {
		return tools.Invalid("flair needs a subreddit")
	}
	return nil
}

// flair returns the id of the post flair of subreddit with this text.
func (c *call) flair(ctx context.Context, subreddit, text string) (string, error) {
	var templates []model.CommunityFlairTemplate
	err := c.do(ctx, "GetFlairs", func(ctx context.Context, gc *gql.Client) (err error) {
		templates, err = flair.PostTemplates(ctx, gc, subreddit)
		return err
	})
	if err != nil {
		return "", err
	}
	var names []string
	for _, t := range templates {
		if t.IsModOnly {
			continue
		}
		if strings.EqualFold(t.Text, text) {
			return t.ID, nil
		}
		names = append(names, t.Text)
	}
	return "", tools.Invalid(fmt.Sprintf("the subreddit has no post flair %q; it has %q", text, names))
}

type createCommentIn struct {
	WriteCommon
	ParentID string `json:"parent_id" jsonschema:"id of the post (t3_...) or comment (t1_...) to answer, with its prefix"`
	Body     string `json:"body" jsonschema:"text of the comment, in Markdown"`
}

func (a *Adapter) createCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_create_comment",
		Description: "Comment on a Reddit post or reply to a comment.",
		Toolset:     toolsetPublish,
	},
		func(ctx context.Context, c *call, in createCommentIn) (string, pin, error) {
			if strings.TrimSpace(in.Body) == "" {
				return "", pin{}, tools.Invalid("body is empty")
			}
			parent, err := c.thing(ctx, in.ParentID)
			if err != nil {
				return "", pin{}, err
			}
			return fmt.Sprintf("reply to %s\n\n%s", parent, in.Body), pin{Thing: parent.id}, nil
		},
		func(ctx context.Context, c *call, in createCommentIn, p pin) (Written, error) {
			var cm *model.Comment
			err := c.do(ctx, "CreateComment", func(ctx context.Context, gc *gql.Client) (err error) {
				cm, err = comments.Reply(ctx, gc, p.Thing, in.Body)
				return err
			})
			if err != nil {
				return Written{}, err
			}
			return Written{ID: cm.ID, URL: permalink(cm.Permalink)}, nil
		})
}

type editIn struct {
	WriteCommon
	ID   string `json:"id" jsonschema:"id of the Account's own text post (t3_...) or comment (t1_...), with its prefix"`
	Body string `json:"body" jsonschema:"the new text, in Markdown; it replaces the whole old text"`
}

func (in editIn) changes(t thing) server.Changes {
	return server.Changes{{Label: "Text", Old: t.text, New: &in.Body}}
}

func (a *Adapter) editTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_edit",
		Description: "Replace the text of one of the Account's own posts or comments. The title of a post and the target of a link post cannot change.",
		Toolset:     toolsetPublish,
		Destructive: true,
		Idempotent:  true,
	},
		func(ctx context.Context, c *call, in editIn) (string, pin, error) {
			if strings.TrimSpace(in.Body) == "" {
				return "", pin{}, tools.Invalid("body is empty")
			}
			old, err := c.ownThing(ctx, in.ID)
			if err != nil {
				return "", pin{}, err
			}
			if old.link {
				return "", pin{}, tools.Invalid("a link post has no text to edit")
			}
			return fmt.Sprintf("replace the text of %s\n\nNew text:\n%s", old, in.Body), pin{Thing: old.id, URL: old.url, Old: in.changes(old).Pin()}, nil
		},
		func(ctx context.Context, c *call, in editIn, p pin) (Written, error) {
			err := server.CheckOld(p.Old, "text", func() (server.Changes, error) {
				now, err := c.thing(ctx, p.Thing)
				return in.changes(now), err
			})
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, "Edit", func(ctx context.Context, gc *gql.Client) (err error) {
				if isPost(p.Thing) {
					_, err = posts.Edit(ctx, gc, p.Thing, in.Body)
				} else {
					_, err = comments.Edit(ctx, gc, p.Thing, in.Body)
				}
				return err
			})
			return Written{ID: p.Thing, URL: p.URL}, err
		})
}

type deleteIn struct {
	WriteCommon
	ID string `json:"id" jsonschema:"id of the Account's own post (t3_...) or comment (t1_...), with its prefix"`
}

func (a *Adapter) deleteTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_delete",
		Description: "Delete one of the Account's own posts or comments. This cannot be undone.",
		Toolset:     toolsetPublish,
		Destructive: true,
		Idempotent:  true,
	},
		func(ctx context.Context, c *call, in deleteIn) (string, pin, error) {
			old, err := c.ownThing(ctx, in.ID)
			if err != nil {
				return "", pin{}, err
			}
			return fmt.Sprintf("delete %s", old), pin{Thing: old.id}, nil
		},
		func(ctx context.Context, c *call, _ deleteIn, p pin) (Written, error) {
			err := c.do(ctx, "Delete", func(ctx context.Context, gc *gql.Client) error {
				if isPost(p.Thing) {
					return posts.Delete(ctx, gc, p.Thing)
				}
				return comments.Delete(ctx, gc, p.Thing)
			})
			return Written{ID: p.Thing}, err
		})
}

// thing is a post or a comment that a write acts on.
type thing struct {
	id, author, place, title, text, url string
	link                                bool
}

func isPost(id string) bool { return strings.HasPrefix(id, "t3_") }

// String shows the thing to the Owner.
func (t thing) String() string {
	kind := "the comment"
	if isPost(t.id) {
		kind = "the post"
	}
	out := fmt.Sprintf("%s of u/%s in r/%s", kind, t.author, t.place)
	if isPost(t.id) {
		out += fmt.Sprintf(" %q", t.title)
	} else if t.title != "" {
		out += fmt.Sprintf(" on the post %q", t.title)
	}
	out += "\n" + t.url
	if t.text != "" {
		out += "\n" + tools.Quote(t.text, quoteCut)
	}
	return out
}

// thing reads the post or comment id, which needs its prefix.
func (c *call) thing(ctx context.Context, id string) (thing, error) {
	id = strings.TrimSpace(id)
	switch {
	case isPost(id):
		var p *model.Post
		err := c.do(ctx, "PostsByIds", func(ctx context.Context, gc *gql.Client) (err error) {
			p, err = posts.Get(ctx, gc, id)
			return err
		})
		if err != nil {
			return thing{}, err
		}
		return thing{
			id: p.ID, author: authorName(p.AuthorInfo), place: subredditName(p.Subreddit), title: p.Title,
			text: markdown(p.Content), url: permalink(p.Permalink), link: !p.IsSelfPost,
		}, nil
	case strings.HasPrefix(id, "t1_"):
		var cm *model.Comment
		err := c.do(ctx, "GetCommentById", func(ctx context.Context, gc *gql.Client) (err error) {
			cm, err = comments.Get(ctx, gc, id)
			return err
		})
		if err != nil {
			return thing{}, err
		}
		t := thing{id: cm.ID, author: authorName(cm.AuthorInfo), text: markdown(cm.Content), url: permalink(cm.Permalink)}
		if p := cm.PostInfo; p != nil {
			t.place, t.title = subredditName(p.Subreddit), p.Title
		}
		return t, nil
	}
	return thing{}, tools.Invalid(fmt.Sprintf("%q is not the id of a post (t3_...) or a comment (t1_...)", id))
}

// ownThing is thing for a post or comment that the Account wrote.
func (c *call) ownThing(ctx context.Context, id string) (thing, error) {
	t, err := c.thing(ctx, id)
	if err == nil && !strings.EqualFold(t.author, c.account) {
		err = tools.Invalid(fmt.Sprintf("%s belongs to u/%s, and account %q can change only its own", t.id, t.author, c.account))
	}
	return t, err
}

func permalink(path string) string {
	if path == "" || strings.HasPrefix(path, "https://") {
		return path
	}
	return "https://www.reddit.com" + path
}

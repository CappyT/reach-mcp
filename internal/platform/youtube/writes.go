package youtube

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	toolsetPublish = "publish"

	// quoteCut is how much of the answered comment the Owner sees.
	quoteCut = 300
)

// pin is the channel that the Owner approved as the author. The ids of the video
// and of the comment are arguments.
type pin struct {
	Channel string `json:"channel"`
	// Old is the digest of the texts that an edit replaces.
	Old string `json:"old,omitempty"`
}

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe. A request of h fails when the Account acts as another channel than
// the one of the pin.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec,
	describe func(ctx context.Context, c *call, in In) (string, pin, error),
	h func(ctx context.Context, c *call, in In) (Out, error)) server.Tool {
	spec.Platform, spec.Toolset, spec.Logger = platform, toolsetPublish, a.logger
	return server.AddPinnedWriteTool(spec, a.limits.CallDeadline, a.mapWriteError,
		func(ctx context.Context, c server.Call, in In) (string, pin, error) {
			return describe(ctx, &call{a: a, account: c.Account}, in)
		},
		func(ctx context.Context, c server.Call, in In, p pin) (Out, error) {
			return h(ctx, &call{a: a, account: c.Account, approved: &p}, in)
		})
}

// Written names what a Write tool created or changed.
type Written struct {
	ID  string `json:"id"`
	URL string `json:"url,omitempty"`
}

type createCommentIn struct {
	Common
	Video   string `json:"video" jsonschema:"video URL or id"`
	Text    string `json:"text" jsonschema:"text of the comment"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"id of the comment or reply to answer"`
}

func (a *Adapter) createCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{Name: "youtube_create_comment", Description: createCommentDescription},
		func(ctx context.Context, c *call, in createCommentIn) (string, pin, error) {
			id, sess, err := c.checkWrite(ctx, in.Video, in.Text)
			if err != nil {
				return "", pin{}, err
			}
			v, err := c.video(ctx, id)
			if err != nil {
				return "", pin{}, err
			}
			video := fmt.Sprintf("the video %q of %q", v.Title, v.ChannelName)
			if in.ReplyTo == "" {
				return fmt.Sprintf("comment on %s\n%s\n%s\n\nComment:\n%s", video, videoURL(id), author(sess), in.Text), pin{Channel: sess.ChannelID()}, nil
			}
			parent, err := c.comment(ctx, id, in.ReplyTo)
			if err != nil {
				return "", pin{}, err
			}
			return fmt.Sprintf("reply to the comment of %q on %s\n%s\n%s\n%s\n\nReply:\n%s",
				cmp.Or(parent.AuthorHandle, parent.AuthorID), video, commentURL(id, in.ReplyTo), author(sess), tools.Quote(parent.Text, quoteCut), in.Text), pin{Channel: sess.ChannelID()}, nil
		},
		func(ctx context.Context, c *call, in createCommentIn) (Written, error) {
			video, err := goyoutube.VideoID(in.Video)
			if err != nil {
				return Written{}, err
			}
			op := "CreateComment"
			if in.ReplyTo != "" {
				op = "Reply"
			}
			id, err := own(ctx, c, op, func(ctx context.Context, sess *goyoutube.Session) (string, error) {
				if in.ReplyTo != "" {
					return sess.Reply(ctx, video, in.ReplyTo, in.Text)
				}
				return sess.CreateComment(ctx, video, in.Text)
			})
			if err != nil {
				return Written{}, err
			}
			return Written{ID: id, URL: commentURL(video, id)}, nil
		})
}

type editCommentIn struct {
	Common
	Video     string `json:"video" jsonschema:"URL or id of the video that holds the comment"`
	CommentID string `json:"comment_id" jsonschema:"id of the Account's own comment or reply"`
	Text      string `json:"text" jsonschema:"new text; it replaces the whole old one"`
}

func (in editCommentIn) changes(cm *goyoutube.Comment) server.Changes {
	return server.Changes{{Label: "Comment", Old: cm.Text, New: &in.Text}}
}

func (a *Adapter) editCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{Name: "youtube_edit_comment", Description: editCommentDescription, Destructive: true, Idempotent: true},
		func(ctx context.Context, c *call, in editCommentIn) (string, pin, error) {
			video, sess, err := c.checkWrite(ctx, in.Video, in.Text)
			if err != nil {
				return "", pin{}, err
			}
			old, err := c.ownComment(ctx, video, in.CommentID)
			if err != nil {
				return "", pin{}, err
			}
			changes := in.changes(old)
			return "edit the comment " + commentURL(video, in.CommentID) + "\n" + author(sess) + changes.String(), pin{Channel: sess.ChannelID(), Old: changes.Pin()}, nil
		},
		func(ctx context.Context, c *call, in editCommentIn) (Written, error) {
			video, err := goyoutube.VideoID(in.Video)
			if err != nil {
				return Written{}, err
			}
			err = server.CheckOld(c.approved.Old, "comment", func() (server.Changes, error) {
				now, err := c.ownComment(ctx, video, in.CommentID)
				if err != nil {
					return nil, err
				}
				return in.changes(now), nil
			})
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, "EditComment", func(ctx context.Context, sess *goyoutube.Session) error {
				return sess.EditComment(ctx, video, in.CommentID, in.Text)
			})
			return Written{ID: in.CommentID, URL: commentURL(video, in.CommentID)}, err
		})
}

type deleteCommentIn struct {
	Common
	Video     string `json:"video" jsonschema:"URL or id of the video that holds the comment"`
	CommentID string `json:"comment_id" jsonschema:"id of the Account's own comment or reply"`
}

func (a *Adapter) deleteCommentTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{Name: "youtube_delete_comment", Description: deleteCommentDescription, Destructive: true, Idempotent: true},
		func(ctx context.Context, c *call, in deleteCommentIn) (string, pin, error) {
			video, sess, err := c.writeTarget(ctx, in.Video)
			if err != nil {
				return "", pin{}, err
			}
			old, err := c.ownComment(ctx, video, in.CommentID)
			if err != nil {
				return "", pin{}, err
			}
			return "delete the comment " + commentURL(video, in.CommentID) + "\n" + author(sess) + "\n\nComment:\n" + old.Text, pin{Channel: sess.ChannelID()}, nil
		},
		func(ctx context.Context, c *call, in deleteCommentIn) (Written, error) {
			video, err := goyoutube.VideoID(in.Video)
			if err != nil {
				return Written{}, err
			}
			err = c.do(ctx, "DeleteComment", func(ctx context.Context, sess *goyoutube.Session) error {
				return sess.DeleteComment(ctx, video, in.CommentID)
			})
			return Written{ID: in.CommentID}, err
		})
}

type createPostIn struct {
	Common
	Text string `json:"text" jsonschema:"text of the post"`
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{Name: "youtube_create_post", Description: createPostDescription},
		func(ctx context.Context, c *call, in createPostIn) (string, pin, error) {
			if strings.TrimSpace(in.Text) == "" {
				return "", pin{}, tools.Invalid("text is empty")
			}
			sess, err := c.channel(ctx)
			if err != nil {
				return "", pin{}, err
			}
			return fmt.Sprintf("new community post on the channel %s\n%s\n\nPost:\n%s", channelName(sess), channelURL(sess.ChannelID()), in.Text), pin{Channel: sess.ChannelID()}, nil
		},
		func(ctx context.Context, c *call, in createPostIn) (Written, error) {
			id, err := own(ctx, c, "CreatePost", func(ctx context.Context, sess *goyoutube.Session) (string, error) {
				return sess.CreatePost(ctx, in.Text)
			})
			if err != nil {
				return Written{}, err
			}
			return Written{ID: id, URL: postURL(id)}, nil
		})
}

// checkWrite is writeTarget for a write with a text. It refuses an empty one.
func (c *call) checkWrite(ctx context.Context, video, text string) (id string, sess *goyoutube.Session, err error) {
	if strings.TrimSpace(text) == "" {
		return "", nil, tools.Invalid("text is empty")
	}
	return c.writeTarget(ctx, video)
}

// writeTarget returns the id of video and the Session of the Account, which names
// its channel. It refuses an Account without a live session, so that the Owner
// approves no write that cannot run.
func (c *call) writeTarget(ctx context.Context, video string) (id string, sess *goyoutube.Session, err error) {
	if id, err = goyoutube.VideoID(video); err != nil {
		return "", nil, err
	}
	sess, err = c.a.sessions.session(ctx, c.account)
	return id, sess, err
}

// author returns the line that names the channel of sess in an Approval.
func author(sess *goyoutube.Session) string { return "as the channel " + channelName(sess) }

// channelName returns the title and the handle of the channel of sess.
func channelName(sess *goyoutube.Session) string {
	name := strconv.Quote(sess.ChannelTitle())
	if h := sess.ChannelHandle(); h != "" {
		name += " (" + h + ")"
	}
	return name
}

// ownComment reads the comment id with the session of the Account, because only
// that answer tells who wrote it. It fails when the Account did not.
func (c *call) ownComment(ctx context.Context, video, id string) (*goyoutube.Comment, error) {
	cm, err := own(ctx, c, "Comment", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Comment, error) {
		return sess.Comment(ctx, video, id)
	})
	if err != nil {
		return nil, err
	}
	if !cm.Own {
		return nil, tools.Invalid(fmt.Sprintf("the comment belongs to %q, and account %q can change only its own", cm.AuthorHandle, c.account))
	}
	return cm, nil
}

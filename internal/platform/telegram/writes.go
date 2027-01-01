package telegram

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	// uploadDeadline replaces the call deadline for a tool that moves a picture.
	uploadDeadline = 2 * time.Minute

	maxText = 4096
	// quoteCut is how much of an existing text the Owner sees next to a write.
	quoteCut = 300

	generalTopic = 1
)

// pin is the target that the Owner approved. A username can get another owner
// before the write, and the address of a picture can serve another one.
type pin struct {
	Chat gotelegram.ChatID `json:"chat"`
	// Message is the message to change, and Topic the topic of a new one.
	Message int `json:"message,omitempty"`
	Topic   int `json:"topic,omitempty"`
	// Picture is the digest of the picture of a new message.
	Picture string `json:"picture,omitempty"`
	// Old is the digest of the texts that an edit replaces.
	Old string `json:"old,omitempty"`
}

// addWriteTool returns a tool that runs h after the Owner approved the text of
// describe. h acts on the pin and never looks up a chat.
func addWriteTool[In server.AccountArg, Out any](a *Adapter, spec server.ToolSpec, deadline time.Duration,
	describe func(ctx context.Context, c *call, in In) (string, pin, error),
	h func(ctx context.Context, c *call, in In, p pin) (Out, error)) server.Tool {
	return server.AddPinnedWriteTool(writeSpec[In](a, spec), deadline, a.mapWriteError,
		func(ctx context.Context, c server.Call, in In) (string, pin, error) {
			return describe(ctx, &call{a: a, account: c.Account}, in)
		},
		func(ctx context.Context, c server.Call, in In, p pin) (Out, error) {
			return h(ctx, &call{a: a, account: c.Account}, in, p)
		})
}

func writeSpec[In any](a *Adapter, spec server.ToolSpec) server.ToolSpec {
	spec.Platform, spec.Logger = platform, a.logger
	spec.Shape = func(tool *mcp.Tool) {
		s := server.SchemaFor[In]()
		if text := s.Properties["text"]; text != nil {
			text.MaxLength = new(maxText)
		}
		tool.InputSchema = s
	}
	return spec
}

// Content is what a new message or post holds.
type Content struct {
	Text     string `json:"text,omitempty" jsonschema:"the text; with image_url it is the caption, which Telegram limits to 1024 characters"`
	ImageURL string `json:"image_url,omitempty" jsonschema:"public https URL of a picture, JPEG or PNG"`
	Silent   bool   `json:"silent,omitempty" jsonschema:"no sound for the receivers"`
}

// describe returns the part of an Approval that shows the content, and the
// digest of its picture.
func (in Content) describe(ctx context.Context, c *call) (text, picture string, err error) {
	var b strings.Builder
	if in.Silent {
		b.WriteString("\nwithout a sound for the receivers")
	}
	if in.ImageURL != "" {
		img, err := c.a.fetchImage(ctx, in.ImageURL)
		if err != nil {
			return "", "", err
		}
		picture = server.PinPicture(ctx, img.JPEG)
		fmt.Fprintf(&b, "\nPicture: %q (%dx%d)", in.ImageURL, img.Width, img.Height)
	}
	if strings.TrimSpace(in.Text) != "" {
		b.WriteString("\n\n" + in.Text)
	} else if in.ImageURL == "" {
		return "", "", tools.Invalid("give text, image_url, or both")
	}
	return b.String(), picture, nil
}

// Written names the message that a Write tool sent or changed.
type Written struct {
	ChatID string `json:"chat_id"`
	// MessageID is absent when Telegram does not name the new message.
	MessageID int    `json:"message_id,omitzero"`
	URL       string `json:"url,omitempty"`
}

// send sends the content to the chat of p.
func (in Content) send(ctx context.Context, c *call, p pin, replyTo int) (Written, error) {
	chat := p.Chat
	o := gotelegram.SendOptions{ReplyTo: replyTo, Topic: p.Topic, Silent: in.Silent}
	op := "SendText"
	send := func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.Sent, error) {
		return sess.SendText(ctx, chat, in.Text, o)
	}
	if in.ImageURL != "" {
		img, err := c.a.fetchImage(ctx, in.ImageURL)
		if err != nil {
			return Written{}, err
		}
		if err := server.CheckPicture(p.Picture, img.JPEG); err != nil {
			return Written{}, err
		}
		op = "SendPhoto"
		send = func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.Sent, error) {
			return sess.SendPhoto(ctx, chat, gotelegram.PhotoUpload{Name: "photo.jpg", Data: img.JPEG}, in.Text, o)
		}
	}
	sent, err := get(ctx, c, op, func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.Sent, error) {
		sent, err := send(ctx, sess)
		lost, ok := errors.AsType[*gotelegram.UnknownOutcomeError](err)
		if !ok || ctx.Err() != nil {
			return sent, err
		}
		// Telegram takes each RandomID once, so the same value settles whether the
		// message arrived and cannot send it twice.
		o.RandomID = lost.RandomID
		again, retryErr := send(ctx, sess)
		switch {
		case retryErr == nil:
			return again, nil
		case errors.Is(retryErr, gotelegram.ErrAlreadySent):
			return &gotelegram.Sent{Chat: chat}, nil
		}
		return nil, err
	})
	if err != nil {
		return Written{}, err
	}
	return Written{ChatID: sent.Chat.String(), MessageID: sent.MessageID, URL: sent.URL}, nil
}

type sendMessageIn struct {
	Common
	Chat string `json:"chat" jsonschema:"chat id, @username or t.me link of a user, a bot or a group"`
	Content
	ReplyTo int `json:"reply_to,omitempty" jsonschema:"id of the message to answer"`
	Topic   int `json:"topic,omitempty" jsonschema:"id of a forum topic; default: the topic of reply_to, else the general one"`
}

func (a *Adapter) sendMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_send_message", Description: sendMessageDescription, Toolset: toolsetDM,
	}, uploadDeadline, describeSend, func(ctx context.Context, c *call, in sendMessageIn, p pin) (Written, error) {
		return in.send(ctx, c, p, in.ReplyTo)
	})
}

func describeSend(ctx context.Context, c *call, in sendMessageIn) (string, pin, error) {
	t, err := c.target(ctx, in.Chat)
	if err != nil {
		return "", pin{}, err
	}
	if err := checkToolset(t.Peer, false); err != nil {
		return "", pin{}, err
	}
	out := "message to the " + describePeer(t.Peer)
	topic := in.Topic
	if in.ReplyTo != 0 {
		m, err := c.message(ctx, t.Peer.ID, in.ReplyTo)
		if err != nil {
			return "", pin{}, err
		}
		if topic = cmp.Or(topic, m.Topic); topic != m.Topic {
			return "", pin{}, tools.Invalid(fmt.Sprintf("the message %d is in the topic %d", m.ID, m.Topic))
		}
		out += fmt.Sprintf("\nin reply to the message %d of %s", m.ID, describePeer(m.Sender))
		if m.Text != "" {
			out += "\n" + tools.Quote(m.Text, quoteCut)
		}
	}
	if topic != 0 {
		title, err := c.topicTitle(ctx, t.Peer, topic)
		if err != nil {
			return "", pin{}, err
		}
		out += fmt.Sprintf("\nin the topic %q", title)
	}
	content, picture, err := in.describe(ctx, c)
	return out + content, pin{Chat: t.Peer.ID, Topic: topic, Picture: picture}, err
}

// topicTitle returns the title of a forum topic, which has the id of the service
// message that created it.
func (c *call) topicTitle(ctx context.Context, forum gotelegram.Peer, topic int) (string, error) {
	if !forum.Forum {
		return "", tools.Invalid("this chat has no topics")
	}
	if topic == generalTopic {
		return "General", nil
	}
	m, err := c.message(ctx, forum.ID, topic)
	if err != nil {
		return "", err
	}
	if m.Service != "topicCreate" {
		return "", tools.Invalid(fmt.Sprintf("%d is not the id of a topic: list them with %s", topic, topicsTool))
	}
	return m.Text, nil
}

type editIn struct {
	Common
	Chat      string `json:"chat" jsonschema:"chat id, @username or t.me link; a link to a message needs no message_id"`
	MessageID int    `json:"message_id,omitempty" jsonschema:"id of the message in the chat"`
	Text      string `json:"text" jsonschema:"new text; it replaces the whole old one"`
}

type deleteIn struct {
	Common
	Chat      string `json:"chat" jsonschema:"chat id, @username or t.me link; a link to a message needs no message_id"`
	MessageID int    `json:"message_id,omitempty" jsonschema:"id of the message in the chat"`
}

type editPostIn struct {
	Common
	Post string `json:"post" jsonschema:"t.me link of the post"`
	Text string `json:"text" jsonschema:"new text; it replaces the whole old one"`
}

type deletePostIn struct {
	Common
	Post string `json:"post" jsonschema:"t.me link of the post"`
}

func (a *Adapter) editMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_edit_message", Description: editMessageDescription, Toolset: toolsetDM, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in editIn) (string, pin, error) {
			return c.describeEdit(ctx, in.Chat, in.MessageID, in.Text, false)
		},
		func(ctx context.Context, c *call, in editIn, p pin) (Written, error) {
			return c.edit(ctx, p, in.Text)
		})
}

func (a *Adapter) editPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_edit_post", Description: editPostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in editPostIn) (string, pin, error) {
			return c.describeEdit(ctx, in.Post, 0, in.Text, true)
		},
		func(ctx context.Context, c *call, in editPostIn, p pin) (Written, error) {
			return c.edit(ctx, p, in.Text)
		})
}

func (a *Adapter) deleteMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_delete_message", Description: deleteMessageDescription, Toolset: toolsetDM, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in deleteIn) (string, pin, error) {
			return c.describeDelete(ctx, in.Chat, in.MessageID, false)
		},
		func(ctx context.Context, c *call, _ deleteIn, p pin) (Written, error) {
			return c.remove(ctx, p)
		})
}

func (a *Adapter) deletePostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_delete_post", Description: deletePostDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in deletePostIn) (string, pin, error) {
			return c.describeDelete(ctx, in.Post, 0, true)
		},
		func(ctx context.Context, c *call, _ deletePostIn, p pin) (Written, error) {
			return c.remove(ctx, p)
		})
}

// ownMessage reads the message that the arguments name and fails when the
// Account did not write it, or when it belongs to the tools of the other
// Toolset.
func (c *call) ownMessage(ctx context.Context, ref string, messageID int, post bool) (*gotelegram.Peer, *gotelegram.Message, error) {
	t, err := c.target(ctx, ref)
	if err != nil {
		return nil, nil, err
	}
	if err := checkToolset(t.Peer, post); err != nil {
		return nil, nil, err
	}
	id := cmp.Or(messageID, t.MessageID)
	if id == 0 && post {
		return nil, nil, errNoPost
	} else if id == 0 {
		return nil, nil, errNoMessage
	}
	m, err := c.message(ctx, t.Peer.ID, id)
	if err != nil {
		return nil, nil, err
	}
	if !m.Own {
		return nil, nil, tools.Invalid(fmt.Sprintf("account %q did not write the message %d, and it can change only its own", c.account, id))
	}
	return &t.Peer, m, nil
}

var errNoPost = tools.Invalid("give the link of a post, such as https://t.me/<channel>/<number>")

// checkToolset keeps the channels in the tools for posts, which are in the
// Toolset publish, and every other chat in the tools for messages.
func checkToolset(p gotelegram.Peer, post bool) error {
	switch channel := p.Kind == gotelegram.KindChannel; {
	case channel && !post:
		return tools.Invalid("this is a channel: use the telegram tools for posts")
	case !channel && post:
		return tools.Invalid("this is not a channel: use the telegram tools for messages")
	}
	return nil
}

func (c *call) describeEdit(ctx context.Context, ref string, messageID int, text string, post bool) (string, pin, error) {
	if strings.TrimSpace(text) == "" {
		return "", pin{}, tools.Invalid("text is empty")
	}
	p, m, err := c.ownMessage(ctx, ref, messageID, post)
	if err != nil {
		return "", pin{}, err
	}
	changes := textChange(m, text)
	return fmt.Sprintf("edit the message %d in the %s%s", m.ID, describePeer(*p), changes), pin{Chat: p.ID, Message: m.ID, Old: changes.Pin()}, nil
}

func textChange(m *gotelegram.Message, text string) server.Changes {
	return server.Changes{{Label: "Text", Old: m.Text, New: &text}}
}

func (c *call) edit(ctx context.Context, p pin, text string) (Written, error) {
	err := server.CheckOld(p.Old, "message", func() (server.Changes, error) {
		m, err := c.message(ctx, p.Chat, p.Message)
		if err != nil {
			return nil, err
		}
		return textChange(m, text), nil
	})
	if err != nil {
		return Written{}, err
	}
	err = c.do(ctx, "EditText", func(ctx context.Context, sess *gotelegram.Session) error {
		return sess.EditText(ctx, p.Chat, p.Message, text)
	})
	return Written{ChatID: p.Chat.String(), MessageID: p.Message}, err
}

func (c *call) describeDelete(ctx context.Context, ref string, messageID int, post bool) (string, pin, error) {
	p, m, err := c.ownMessage(ctx, ref, messageID, post)
	if err != nil {
		return "", pin{}, err
	}
	out := fmt.Sprintf("delete the message %d in the %s", m.ID, describePeer(*p))
	if m.Media != nil {
		out += "\nwith an attachment: " + m.Media.Kind
	}
	if m.Text != "" {
		out += "\n" + tools.Quote(m.Text, quoteCut)
	}
	return out, pin{Chat: p.ID, Message: m.ID}, nil
}

func (c *call) remove(ctx context.Context, p pin) (Written, error) {
	err := c.do(ctx, "Delete", func(ctx context.Context, sess *gotelegram.Session) error {
		return sess.Delete(ctx, p.Chat, p.Message)
	})
	return Written{ChatID: p.Chat.String(), MessageID: p.Message}, err
}

type createPostIn struct {
	Common
	Channel string `json:"channel" jsonschema:"chat id, @username or t.me link of a channel that the Account administers"`
	Content
}

func (a *Adapter) createPostTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_create_post", Description: createPostDescription, Toolset: toolsetPublish,
	}, uploadDeadline,
		func(ctx context.Context, c *call, in createPostIn) (string, pin, error) {
			id, _, err := c.chatID(ctx, in.Channel)
			if err != nil {
				return "", pin{}, err
			}
			d, err := c.details(ctx, id)
			if err != nil {
				return "", pin{}, err
			}
			if err := checkToolset(d.Peer, true); err != nil {
				return "", pin{}, err
			}
			if d.Role == "" {
				return "", pin{}, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("account %q does not administer this channel", c.account)}
			}
			content, picture, err := in.describe(ctx, c)
			return "post in the " + describePeer(d.Peer) + content, pin{Chat: id, Picture: picture}, err
		},
		func(ctx context.Context, c *call, in createPostIn, p pin) (Written, error) {
			return in.send(ctx, c, p, 0)
		})
}

type updateProfileIn struct {
	Common
	FirstName *string `json:"first_name,omitempty" jsonschema:"new first name"`
	LastName  *string `json:"last_name,omitempty" jsonschema:"new last name; an empty one removes it"`
	Bio       *string `json:"bio,omitempty" jsonschema:"new bio, at most 70 characters, or 140 with Telegram Premium; an empty one removes it"`
}

// updateProfileOut holds the fields that changed.
type updateProfileOut struct {
	FirstName *string `json:"first_name,omitempty"`
	LastName  *string `json:"last_name,omitempty"`
	Bio       *string `json:"bio,omitempty"`
}

func (in updateProfileIn) changes(me *gotelegram.User) server.Changes {
	return server.Changes{
		{Label: "First name", Old: me.FirstName, New: in.FirstName},
		{Label: "Last name", Old: me.LastName, New: in.LastName},
		{Label: "Bio", Old: me.Bio, New: in.Bio},
	}
}

func (c *call) me(ctx context.Context) (*gotelegram.User, error) {
	return get(ctx, c, "Me", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.User, error) {
		return sess.Me(ctx)
	})
}

func (a *Adapter) updateProfileTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "telegram_update_profile", Description: updateProfileDescription, Toolset: toolsetPublish, Destructive: true, Idempotent: true,
	}, a.limits.CallDeadline,
		func(ctx context.Context, c *call, in updateProfileIn) (string, pin, error) {
			if in.FirstName == nil && in.LastName == nil && in.Bio == nil {
				return "", pin{}, tools.Invalid("give first_name, last_name, bio, or several of them")
			}
			if in.FirstName != nil && strings.TrimSpace(*in.FirstName) == "" {
				return "", pin{}, tools.Invalid("first_name is empty")
			}
			me, err := c.me(ctx)
			if err != nil {
				return "", pin{}, err
			}
			changes := in.changes(me)
			return "edit the profile of the " + describePeer(me.Peer) + changes.String(), pin{Chat: me.Peer.ID, Old: changes.Pin()}, nil
		},
		func(ctx context.Context, c *call, in updateProfileIn, p pin) (updateProfileOut, error) {
			err := server.CheckOld(p.Old, "profile", func() (server.Changes, error) {
				me, err := c.me(ctx)
				if err != nil {
					return nil, err
				}
				return in.changes(me), nil
			})
			if err != nil {
				return updateProfileOut{}, err
			}
			err = c.do(ctx, "EditProfile", func(ctx context.Context, sess *gotelegram.Session) error {
				return sess.EditProfile(ctx, gotelegram.ProfileEdit{FirstName: in.FirstName, LastName: in.LastName, Bio: in.Bio})
			})
			return updateProfileOut{FirstName: in.FirstName, LastName: in.LastName, Bio: in.Bio}, err
		})
}

// describePeer names p for an Approval. The quotes show where a name ends that
// another person chose.
func describePeer(p gotelegram.Peer) string {
	out := fmt.Sprintf("%s %q", p.Kind, p.Name)
	if p.Username != "" {
		out += ", @" + p.Username
	} else {
		out += ", id " + p.ID.String()
	}
	if p.Members > 0 {
		out += fmt.Sprintf(", %d members", p.Members)
	}
	if p.Scam {
		out += ", marked as scam by Telegram"
	}
	if p.Deleted {
		out += ", a deleted account"
	}
	return out
}

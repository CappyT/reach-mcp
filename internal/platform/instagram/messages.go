package instagram

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/direct"
	"github.com/CappyT/go-instagram/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	conversationsTool = "instagram_list_conversations"
	messagesTool      = "instagram_get_messages"
	toolsetDM         = "dm"

	folderPrimary  = "primary"
	folderGeneral  = "general"
	folderRequests = "requests"

	// threadCount and messageCount are the page sizes that ran live.
	threadCount  = 20
	messageCount = 20
)

// Conversation is one private chat.
type Conversation struct {
	ID           string       `json:"id"`
	Title        string       `json:"title,omitempty"`
	Participants []Author     `json:"participants"`
	Group        bool         `json:"group,omitzero"`
	Unread       bool         `json:"unread"`
	Request      bool         `json:"request,omitzero"`
	LastActivity string       `json:"last_activity,omitempty"`
	LastMessage  *ChatMessage `json:"last_message,omitempty"`
}

// ChatMessage is one message of a chat.
type ChatMessage struct {
	ID     string `json:"id"`
	Sender string `json:"sender,omitempty"`
	Own    bool   `json:"own"`
	SentAt string `json:"sent_at,omitempty"`
	// Kind is the item type of Instagram, such as text, media or voice_media.
	Kind          string       `json:"kind"`
	Text          string       `json:"text,omitempty"`
	TextTruncated bool         `json:"text_truncated,omitzero"`
	SharedPost    string       `json:"shared_post,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
}

// Attachment is a card in a message, such as a shared reel or a link.
type Attachment struct {
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	URL   string `json:"url,omitempty"`
}

func newConversation(t model.DirectThread, bodyCut int) Conversation {
	out := Conversation{
		ID: t.ThreadID, Participants: []Author{}, Group: t.IsGroup, Unread: t.Unread(), Request: t.Pending,
		LastActivity: microTime(t.LastActivityAt),
	}
	if t.Named {
		out.Title = t.ThreadTitle
	}
	for _, u := range t.Users {
		out.Participants = append(out.Participants, newAuthor(&u))
	}
	if len(t.Items) > 0 {
		out.LastMessage = new(newChatMessage(t, t.Items[0], bodyCut))
	}
	return out
}

func newChatMessage(t model.DirectThread, item model.DirectItem, bodyCut int) ChatMessage {
	out := ChatMessage{ID: item.ItemID, Own: item.IsSentByViewer || item.UserID == t.ViewerID, SentAt: microTime(item.Timestamp), Kind: item.ItemType}
	for _, users := range [][]model.User{t.Users, t.LeftUsers} {
		for _, u := range users {
			if u.UserID() == item.UserID {
				out.Sender = u.Username
			}
		}
	}
	out.Text, out.TextTruncated = tools.Cut(messageText(item), bodyCut)
	if m := item.SharedMedia(); m != nil {
		out.SharedPost = postURL(*m)
	}
	for _, a := range item.Attachments {
		out.Attachments = append(out.Attachments, Attachment{
			Title: cmp.Or(a.Title, a.HeaderTitle), Text: cmp.Or(a.Caption, a.Subtitle, a.HeaderSubtitle), URL: a.TargetURL,
		})
	}
	if l := item.Link; l != nil && l.Context.URL != "" {
		out.Attachments = append(out.Attachments, Attachment{Title: l.Context.Title, Text: l.Context.Summary, URL: l.Context.URL})
	}
	return out
}

// messageText returns the text of item, which each item type keeps in another
// field.
func messageText(item model.DirectItem) string {
	texts := []string{item.Text}
	if item.Link != nil {
		texts = append(texts, item.Link.Text)
	}
	for _, s := range []*model.DirectShare{item.DirectMediaShare, item.Clip, item.FelixShare, item.ReelShare, item.StoryShare} {
		if s != nil {
			texts = append(texts, s.Text, s.Message)
		}
	}
	if item.ActionLog != nil {
		texts = append(texts, item.ActionLog.Description)
	}
	for _, n := range []*model.DirectNotice{item.Placeholder, item.Expired} {
		if n != nil {
			texts = append(texts, n.Message, n.Title)
		}
	}
	return cmp.Or(append(texts, item.Like)...)
}

// microTime formats a unix time in microseconds as RFC 3339 UTC, or "" for 0.
func microTime(usec model.Int) string {
	if usec == 0 {
		return ""
	}
	return tools.TimeString(time.UnixMicro(usec.Int64()))
}

type conversationsIn struct {
	Common
	Folder    string `json:"folder,omitempty" jsonschema:"which chats to list; default primary"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type conversationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Conversations []Conversation `json:"conversations"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

func (a *Adapter) conversationsTool() server.Tool {
	return addToolIn(a, toolsetDM, conversationsTool, conversationsDescription,
		map[string][]any{"folder": {folderPrimary, folderGeneral, folderRequests}},
		func(ctx context.Context, c *call, in conversationsIn) (conversationsOut, error) {
			folder := cmp.Or(in.Folder, folderPrimary)
			tok, err := readPageToken(in.PageToken, conversationsTool, folder)
			if err != nil {
				return conversationsOut{}, err
			}
			opts := direct.InboxOptions{Cursor: tok.MaxID, Limit: threadCount}
			if folder == folderGeneral {
				opts.Folder = direct.FolderGeneral
			}
			var box *model.DirectInbox
			err = c.do(ctx, "direct.Inbox", func(ctx context.Context, sess *goinstagram.Session) (err error) {
				if folder == folderRequests {
					box, err = sess.Direct().Pending(ctx, opts)
				} else {
					box, err = sess.Direct().Inbox(ctx, opts)
				}
				return err
			})
			if err != nil {
				return conversationsOut{}, err
			}
			out := conversationsOut{Untrusted: true, Conversations: []Conversation{}}
			for _, t := range box.Inbox.Threads {
				out.Conversations = append(out.Conversations, newConversation(t, a.limits.BodyCut))
			}
			out.NextPageToken = tok.next("", cursor(box.Inbox.HasOlder, box.Inbox.OldestCursor))
			return out, nil
		})
}

type messagesIn struct {
	Common
	ConversationID string `json:"conversation_id" jsonschema:"id from instagram_list_conversations"`
	PageToken      string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments, for older messages"`
}

type messagesOut struct {
	Untrusted     bool          `json:"untrusted"`
	Messages      []ChatMessage `json:"messages"`
	NextPageToken string        `json:"next_page_token,omitempty"`
}

func (a *Adapter) messagesTool() server.Tool {
	return addToolIn(a, toolsetDM, messagesTool, messagesDescription, nil,
		func(ctx context.Context, c *call, in messagesIn) (messagesOut, error) {
			tok, err := readPageToken(in.PageToken, messagesTool, in.ConversationID)
			if err != nil {
				return messagesOut{}, err
			}
			t, err := c.thread(ctx, in.ConversationID, tok.MaxID)
			if err != nil {
				return messagesOut{}, err
			}
			out := messagesOut{Untrusted: true, Messages: []ChatMessage{}}
			for _, item := range t.Items {
				if !item.HideInThread {
					out.Messages = append(out.Messages, newChatMessage(*t, item, a.limits.BodyCut))
				}
			}
			out.NextPageToken = tok.next("", cursor(t.HasOlder, t.OldestCursor))
			return out, nil
		})
}

// thread reads one page of the chat id.
func (c *call) thread(ctx context.Context, id, cursor string) (*model.DirectThread, error) {
	if !numeric.MatchString(id) {
		return nil, tools.Invalid("conversation_id is not an id from " + conversationsTool)
	}
	var t *model.DirectThread
	err := c.do(ctx, "direct.Thread", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		t, err = sess.Direct().Thread(ctx, id, direct.ThreadOptions{Cursor: cursor, Limit: messageCount})
		return err
	})
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, &tools.Error{Code: tools.CodeNotFound, Msg: "the Account has no such conversation"}
	}
	return t, nil
}

type sendMessageIn struct {
	Common
	ConversationID string `json:"conversation_id,omitempty" jsonschema:"id from instagram_list_conversations"`
	To             string `json:"to,omitempty" jsonschema:"username, profile URL or numeric id of the receiver, in place of conversation_id"`
	Text           string `json:"text" jsonschema:"the message"`
}

// Sent names the message that a send tool sent.
type Sent struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id,omitempty"`
}

func (a *Adapter) sendMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "instagram_send_message", Description: sendMessageDescription, Toolset: toolsetDM,
	}, a.limits.CallDeadline, describeMessage, sendMessage)
}

func describeMessage(ctx context.Context, c *call, in sendMessageIn) (string, pin, error) {
	if strings.TrimSpace(in.Text) == "" {
		return "", pin{}, tools.Invalid("text is empty")
	}
	if (in.ConversationID == "") == (in.To == "") {
		return "", pin{}, tools.Invalid("give either conversation_id or to")
	}
	if in.To != "" {
		u, err := c.receiver(ctx, in.To)
		if err != nil {
			return "", pin{}, err
		}
		return fmt.Sprintf("message to %s\n\n%s", person(u), in.Text), pin{User: u.UserID().String()}, nil
	}
	t, err := c.thread(ctx, in.ConversationID, "")
	if err != nil {
		return "", pin{}, err
	}
	if t.Pending {
		return "", pin{}, &tools.Error{Code: tools.CodeUnavailable, Msg: "this chat is a request: the Owner must accept it in the Instagram app before an answer"}
	}
	var names []string
	for _, u := range t.Users {
		names = append(names, person(&u))
	}
	target := cmp.Or(strings.Join(names, ", "), "a chat without other members")
	if t.Named {
		target += fmt.Sprintf(" in the chat %q", t.ThreadTitle)
	}
	return fmt.Sprintf("message to %s\n\n%s", target, in.Text), pin{Thread: in.ConversationID}, nil
}

func sendMessage(ctx context.Context, c *call, in sendMessageIn, p pin) (Sent, error) {
	to := direct.Target{ThreadID: p.Thread}
	if p.User != "" {
		to.UserIDs = []string{p.User}
	}
	var res *direct.Sent
	err := c.do(ctx, opSend, func(ctx context.Context, sess *goinstagram.Session) (err error) {
		res, err = sess.Direct().SendText(ctx, to, in.Text, "")
		return err
	})
	if err != nil {
		return Sent{}, err
	}
	return Sent{ConversationID: cmp.Or(res.ThreadID, p.Thread), MessageID: res.ItemID}, nil
}

func (c *call) receiver(ctx context.Context, ref string) (*model.User, error) {
	id, err := c.user(ctx, ref)
	if err != nil {
		return nil, err
	}
	return c.profile(ctx, id)
}

// person names u for an Approval. The quotes show where a name ends that another
// person chose.
func person(u *model.User) string {
	if u.FullName == "" {
		return "@" + u.Username
	}
	return fmt.Sprintf("@%s (%q)", u.Username, u.FullName)
}

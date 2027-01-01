package twitter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/direct"
	"github.com/CappyT/go-twitter/model"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	conversationsTool = "x_list_conversations"
	messagesTool      = "x_get_messages"
	toolsetDM         = "dm"

	// inboxPages is how far back a send looks for the members of a chat.
	inboxPages = 3

	encryptedMsg = "this chat accepts only encrypted messages, which this server cannot write: the Owner answers it on x.com"
)

// conversationID matches the ids that go-twitter returns: two user ids, or a
// group.
var conversationID = regexp.MustCompile(`^(?:\d{1,20}:\d{1,20}|g\d{1,20})$`)

// Conversation is one private chat.
type Conversation struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
	// Participants are the other members. X names only some members of a large
	// group.
	Participants []Author `json:"participants"`
	Group        bool     `json:"group,omitzero"`
	Unread       bool     `json:"unread"`
	Muted        bool     `json:"muted,omitzero"`
	Archived     bool     `json:"archived,omitzero"`
	// Encrypted tells that the last message is encrypted.
	Encrypted   bool         `json:"encrypted"`
	LastMessage *ChatMessage `json:"last_message,omitempty"`
	// Unreadable tells that go-twitter does not know the form of this chat.
	Unreadable bool `json:"unreadable,omitzero"`
}

// ChatMessage is one message of a chat. An encrypted one has no text.
type ChatMessage struct {
	ID            string       `json:"id"`
	SenderID      string       `json:"sender_id,omitempty"`
	Own           bool         `json:"own"`
	SentAt        string       `json:"sent_at,omitempty"`
	Encrypted     bool         `json:"encrypted,omitzero"`
	Text          string       `json:"text,omitempty"`
	TextTruncated bool         `json:"text_truncated,omitzero"`
	Edited        bool         `json:"edited,omitzero"`
	ReplyToID     string       `json:"reply_to_id,omitempty"`
	Attachments   []Attachment `json:"attachments,omitempty"`
	Reactions     []Reaction   `json:"reactions,omitempty"`
	// Unreadable tells that go-twitter does not know the form of this message.
	Unreadable bool `json:"unreadable,omitzero"`
}

// Attachment is a file, a post or a link in a message.
type Attachment struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Reaction is an emoji on a message.
type Reaction struct {
	Emoji    string `json:"emoji"`
	SenderID string `json:"sender_id"`
}

func newChatMessage(m direct.Message, self string, bodyCut int) ChatMessage {
	out := ChatMessage{
		ID: m.ID, SenderID: m.SenderID, Own: m.SenderID == self, SentAt: tools.TimeString(m.SentAt),
		Encrypted: m.Encrypted, Edited: m.Edited, ReplyToID: m.ReplyToID, Unreadable: m.Unreadable,
	}
	out.Text, out.TextTruncated = tools.Cut(m.Text, bodyCut)
	for _, a := range m.Attachments {
		out.Attachments = append(out.Attachments, Attachment{Kind: a.Type, Name: a.Name, URL: a.URL})
	}
	for _, r := range m.Reactions {
		out.Reactions = append(out.Reactions, Reaction(r))
	}
	return out
}

func isEncrypted(c direct.Conversation) bool { return c.Last != nil && c.Last.Encrypted }

type conversationsIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call"`
}

type conversationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Conversations []Conversation `json:"conversations"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

func (a *Adapter) conversationsTool() server.Tool {
	return addToolIn(a, toolsetDM, conversationsTool, conversationsDescription, nil,
		func(ctx context.Context, c *call, in conversationsIn) (conversationsOut, error) {
			tok, err := readPageToken(in.PageToken, conversationsTool)
			if err != nil {
				return conversationsOut{}, err
			}
			sess, err := a.sessions.session(ctx, c.account)
			if err != nil {
				return conversationsOut{}, err
			}
			page, err := c.inbox(ctx, tok.Cursor)
			if err != nil {
				return conversationsOut{}, err
			}
			out := conversationsOut{Untrusted: true, Conversations: []Conversation{}, NextPageToken: tok.next(page.Next)}
			for _, chat := range page.Conversations {
				item := Conversation{
					ID: chat.ID, Title: chat.Name, Participants: newAuthors(chat.Participants), Group: chat.Group,
					Unread: chat.Unread, Muted: chat.Muted, Archived: chat.Archived, Encrypted: isEncrypted(chat), Unreadable: chat.Unreadable,
				}
				if chat.Last != nil {
					item.LastMessage = new(newChatMessage(*chat.Last, sess.UserID(), a.limits.BodyCut))
				}
				out.Conversations = append(out.Conversations, item)
			}
			return out, nil
		})
}

// inbox reads one page of the chats.
func (c *call) inbox(ctx context.Context, cursor string) (*direct.ConversationPage, error) {
	return get(ctx, c, "direct.Conversations", func(ctx context.Context, sess *gotwitter.Session) (*direct.ConversationPage, error) {
		return sess.Direct().Conversations(ctx, model.PageOptions{Cursor: cursor})
	})
}

type messagesIn struct {
	Common
	ConversationID string `json:"conversation_id" jsonschema:"id from x_list_conversations"`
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
			if err := checkConversationID(in.ConversationID); err != nil {
				return messagesOut{}, err
			}
			tok, err := readPageToken(in.PageToken, messagesTool, in.ConversationID)
			if err != nil {
				return messagesOut{}, err
			}
			sess, err := a.sessions.session(ctx, c.account)
			if err != nil {
				return messagesOut{}, err
			}
			page, err := get(ctx, c, opMessages, func(ctx context.Context, sess *gotwitter.Session) (*direct.MessagePage, error) {
				return sess.Direct().Messages(ctx, in.ConversationID, model.PageOptions{Cursor: tok.Cursor})
			})
			if err != nil {
				return messagesOut{}, err
			}
			out := messagesOut{Untrusted: true, Messages: []ChatMessage{}, NextPageToken: tok.next(page.Next)}
			for _, m := range page.Messages {
				out.Messages = append(out.Messages, newChatMessage(m, sess.UserID(), a.limits.BodyCut))
			}
			return out, nil
		})
}

func checkConversationID(id string) error {
	if !conversationID.MatchString(id) {
		return tools.Invalid("conversation_id is not an id from " + conversationsTool)
	}
	return nil
}

type sendMessageIn struct {
	Common
	ConversationID string `json:"conversation_id,omitempty" jsonschema:"id from x_list_conversations"`
	To             string `json:"to,omitempty" jsonschema:"handle or profile URL of the receiver, in place of conversation_id"`
	Text           string `json:"text" jsonschema:"the message"`
}

// Sent names the message that a send tool sent.
type Sent struct {
	MessageID string `json:"message_id,omitempty"`
}

func (a *Adapter) sendMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "x_send_message", Description: sendMessageDescription, Toolset: toolsetDM,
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
		return fmt.Sprintf("message to %s\n\n%s", person(*u), in.Text), pin{To: u.ID}, nil
	}
	chat, err := c.conversation(ctx, in.ConversationID)
	if err != nil {
		return "", pin{}, err
	}
	if isEncrypted(*chat) {
		return "", pin{}, &tools.Error{Code: tools.CodeUnavailable, Msg: encryptedMsg}
	}
	var names []string
	for _, u := range chat.Participants {
		names = append(names, person(u))
	}
	target := strings.Join(names, ", ")
	if chat.Group {
		target = fmt.Sprintf("the group %q (%s). X names only some members of a group. Here it names: %s", chat.Name, chat.ID, cmp.Or(target, "nobody"))
	}
	target = cmp.Or(target, "a chat without other members")
	return fmt.Sprintf("message to %s\n\n%s", target, in.Text), pin{Chat: chat.ID, Group: chat.Group, Members: memberIDs(*chat)}, nil
}

// memberIDs returns the sorted ids of the members that X names.
func memberIDs(chat direct.Conversation) []string {
	var ids []string
	for _, u := range chat.Participants {
		ids = append(ids, u.ID)
	}
	slices.Sort(ids)
	return ids
}

func sendMessage(ctx context.Context, c *call, in sendMessageIn, p pin) (Sent, error) {
	// The id of a chat of two names both users, so only a group can change.
	if p.Group {
		chat, err := c.conversation(ctx, p.Chat)
		if errors.Is(err, errNotListed) {
			return Sent{}, notApproved("the group is no longer among the newest chats of the Account, so its members are unknown")
		}
		if err != nil {
			return Sent{}, err
		}
		if !slices.Equal(memberIDs(*chat), p.Members) {
			return Sent{}, notApproved("the members of the group changed after the Approval")
		}
	}
	m, err := get(ctx, c, opSend, func(ctx context.Context, sess *gotwitter.Session) (*direct.Message, error) {
		if p.To != "" {
			return sess.Direct().SendToUser(ctx, p.To, in.Text)
		}
		return sess.Direct().Send(ctx, p.Chat, in.Text)
	})
	if err != nil {
		return Sent{}, err
	}
	return Sent{MessageID: m.ID}, nil
}

// receiver reads the user that gets a message.
func (c *call) receiver(ctx context.Context, ref string) (*model.User, error) {
	sess, err := c.a.sessions.session(ctx, c.account)
	if err != nil {
		return nil, err
	}
	u, err := c.user(ctx, "to", ref)
	if err != nil {
		return nil, err
	}
	if u.ID == sess.UserID() {
		return nil, tools.Invalid("to is the Account itself")
	}
	return u, nil
}

var errNotListed = &tools.Error{Code: tools.CodeNotFound, Msg: "the chat is not among the newest ones of the Account. For a chat of two, name the member with to; a group needs a new message in the X app first"}

// conversation finds the chat id among the newest ones, because X names the
// members of a chat only there.
func (c *call) conversation(ctx context.Context, id string) (*direct.Conversation, error) {
	if err := checkConversationID(id); err != nil {
		return nil, err
	}
	var cursor string
	for range inboxPages {
		page, err := c.inbox(ctx, cursor)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(page.Conversations, func(chat direct.Conversation) bool { return chat.ID == id }); i >= 0 {
			if page.Conversations[i].Unreadable {
				return nil, &tools.Error{Code: tools.CodeInternal, Msg: outdatedMsg}
			}
			return &page.Conversations[i], nil
		}
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	return nil, errNotListed
}

// person names a user for the Owner. The quotes show where a name ends that
// another person chose. X does not always send the handle of a
// member of a chat.
func person(u model.User) string {
	switch {
	case u.Handle == "" && u.ID == "":
		return "a user that X does not name"
	case u.Handle == "":
		return "user " + u.ID
	case u.Name == "":
		return "@" + u.Handle
	}
	return fmt.Sprintf("@%s (%q)", u.Handle, u.Name)
}

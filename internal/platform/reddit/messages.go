package reddit

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/inbox"
	"github.com/CappyT/go-reddit/matrix"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/users"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	toolsetDM         = "dm"
	conversationsPage = 25
	messagesPage      = 30
)

// Conversation is one chat of the inbox.
type Conversation struct {
	ID           string       `json:"id" reddit:"Room.ID"`
	Name         string       `json:"name,omitempty" reddit:"Room.Name"`
	Participants []string     `json:"participants" reddit:"Room.Participants.Username"`
	MemberCount  int          `json:"member_count" reddit:"Room.MemberCount"`
	Unread       int          `json:"unread" reddit:"Room.Unread"`
	Request      bool         `json:"request,omitzero" reddit:"Room.Invite"`
	Spam         bool         `json:"spam,omitzero" reddit:"Room.Spam"`
	LastActivity string       `json:"last_activity,omitempty" reddit:"Room.LastActivity"`
	LastMessage  *ChatMessage `json:"last_message,omitempty" reddit:"Room.LastMessage"`
}

// ChatMessage is one message of a chat.
type ChatMessage struct {
	ID            string `json:"id" reddit:"Message.ID"`
	Sender        string `json:"sender" reddit:"Message.Sender"`
	Own           bool   `json:"own" reddit:"Message.Own"`
	SentAt        string `json:"sent_at" reddit:"Message.SentAt"`
	Kind          string `json:"kind" reddit:"Message.Kind"`
	Text          string `json:"text" reddit:"Message.Text"`
	TextTruncated bool   `json:"text_truncated"`
	MediaURL      string `json:"media_url,omitempty" reddit:"Message.MediaURL"`
	Edited        bool   `json:"edited,omitzero" reddit:"Message.Edited"`
	Deleted       bool   `json:"deleted,omitzero" reddit:"Message.Redacted"`
}

func newChatMessage(m matrix.Message, bodyCut int) ChatMessage {
	text, cut := tools.Cut(m.Text, bodyCut)
	return ChatMessage{
		ID: m.ID, Sender: m.Sender, Own: m.Own, SentAt: tools.TimeString(m.SentAt), Kind: string(m.Kind),
		Text: text, TextTruncated: cut, MediaURL: m.MediaURL, Edited: m.Edited, Deleted: m.Redacted,
	}
}

func usernames(r matrix.Room) []string {
	names := make([]string, 0, len(r.Participants))
	for _, u := range r.Participants {
		if u.Username != "" {
			names = append(names, u.Username)
		}
	}
	return names
}

type conversationsIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page"`
}

type conversationsOut struct {
	Conversations []Conversation `json:"conversations"`
	NextPageToken string         `json:"next_page_token,omitempty"`
	Untrusted     bool           `json:"untrusted"`
}

type conversationsToken struct {
	Offset int `json:"o"`
}

// rooms reads the whole chat inbox: Reddit sends it in one answer.
func (c *call) rooms(ctx context.Context, opts matrix.RoomsOptions) ([]matrix.Room, error) {
	var rooms []matrix.Room
	err := c.do(ctx, "matrix.Rooms", func(ctx context.Context, _ *gql.Client) (err error) {
		rooms, err = c.sess.Matrix().Rooms(ctx, opts)
		return err
	})
	return rooms, err
}

func (a *Adapter) conversationsTool() server.Tool {
	return addToolIn(a, toolsetDM, "reddit_list_conversations",
		"List the Account's private chats, the latest activity first, with the last message of each. request marks a chat that the Account has not accepted yet. Reading does not accept it and marks nothing as read."+untrustedNote,
		nil,
		func(ctx context.Context, c *call, in conversationsIn) (conversationsOut, error) {
			var tok conversationsToken
			if in.PageToken != "" {
				if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
					return conversationsOut{}, err
				}
				if tok.Offset <= 0 {
					return conversationsOut{}, tools.Invalid("page_token is not a token this tool returned")
				}
			}
			rooms, err := c.rooms(ctx, matrix.RoomsOptions{})
			if err != nil {
				return conversationsOut{}, err
			}
			out := conversationsOut{Conversations: []Conversation{}, Untrusted: true}
			rooms = rooms[min(tok.Offset, len(rooms)):]
			if len(rooms) > conversationsPage {
				rooms = rooms[:conversationsPage]
				out.NextPageToken = tools.EncodePageToken(conversationsToken{Offset: tok.Offset + conversationsPage})
			}
			for _, r := range rooms {
				conv := Conversation{
					ID: r.ID, Name: r.Name, Participants: usernames(r), MemberCount: r.MemberCount, Unread: r.Unread,
					Request: r.Invite, Spam: r.Spam, LastActivity: tools.TimeString(r.LastActivity),
				}
				if r.LastMessage != nil {
					conv.LastMessage = new(newChatMessage(*r.LastMessage, a.limits.BodyCut))
				}
				out.Conversations = append(out.Conversations, conv)
			}
			return out, nil
		})
}

type messagesIn struct {
	Common
	ConversationID string `json:"conversation_id" jsonschema:"id from reddit_list_conversations"`
	PageToken      string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page, for older messages"`
}

type messagesOut struct {
	Messages      []ChatMessage `json:"messages"`
	NextPageToken string        `json:"next_page_token,omitempty"`
	Untrusted     bool          `json:"untrusted"`
}

type messagesToken struct {
	Conversation string `json:"c"`
	Page         string `json:"p"`
}

func (a *Adapter) messagesTool() server.Tool {
	return addToolIn(a, toolsetDM, "reddit_get_messages",
		"Read a private chat, newest message first. The last page can be empty. Reading marks nothing as read."+untrustedNote,
		nil,
		func(ctx context.Context, c *call, in messagesIn) (messagesOut, error) {
			if err := checkConversationID(in.ConversationID); err != nil {
				return messagesOut{}, err
			}
			var tok messagesToken
			if in.PageToken != "" {
				if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
					return messagesOut{}, err
				}
				if tok.Conversation != in.ConversationID || tok.Page == "" {
					return messagesOut{}, tools.Invalid("page_token belongs to another conversation")
				}
			}
			var page *matrix.MessagePage
			err := c.do(ctx, "matrix.Messages", func(ctx context.Context, _ *gql.Client) (err error) {
				page, err = c.sess.Matrix().Messages(ctx, in.ConversationID, tok.Page, messagesPage)
				return err
			})
			if err != nil {
				return messagesOut{}, err
			}
			out := messagesOut{Messages: []ChatMessage{}, Untrusted: true}
			for _, m := range page.Messages {
				out.Messages = append(out.Messages, newChatMessage(m, a.limits.BodyCut))
			}
			if page.NextPage != "" {
				out.NextPageToken = tools.EncodePageToken(messagesToken{Conversation: in.ConversationID, Page: page.NextPage})
			}
			return out, nil
		})
}

func checkConversationID(id string) error {
	if !strings.HasPrefix(id, "!") {
		return tools.Invalid("conversation_id is not an id from reddit_list_conversations")
	}
	return nil
}

type sendMessageIn struct {
	WriteCommon
	ConversationID string `json:"conversation_id,omitempty" jsonschema:"id from reddit_list_conversations, to write in a chat that exists"`
	To             string `json:"to,omitempty" jsonschema:"username, to open a new chat; use conversation_id when a chat with this user exists"`
	Subject        string `json:"subject,omitempty" jsonschema:"title of the new chat; required with to"`
	Text           string `json:"text" jsonschema:"the message, as plain text"`
}

// Sent names the message that a send tool sent.
type Sent struct {
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id,omitempty"`
}

func (a *Adapter) sendMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name:        "reddit_send_message",
		Description: "Send a private chat message, in an existing chat (conversation_id) or to a user (to and subject).",
		Toolset:     toolsetDM,
	}, describeMessage, sendMessage)
}

func describeMessage(ctx context.Context, c *call, in sendMessageIn) (string, pin, error) {
	if strings.TrimSpace(in.Text) == "" {
		return "", pin{}, tools.Invalid("text is empty")
	}
	if (in.ConversationID == "") == (in.To == "") {
		return "", pin{}, tools.Invalid("give either conversation_id or to")
	}
	if in.To != "" {
		if strings.TrimSpace(in.Subject) == "" {
			return "", pin{}, tools.Invalid("a new chat needs a subject")
		}
		who, err := c.recipient(ctx, in.To)
		if err != nil {
			return "", pin{}, err
		}
		return fmt.Sprintf("open a chat with %q\n\nSubject: %q\n\n%s", "u/"+users.Normalize(in.To), in.Subject, in.Text), pin{User: who.ID}, nil
	}
	if in.Subject != "" {
		return "", pin{}, tools.Invalid("subject applies to a new chat only")
	}
	if err := checkConversationID(in.ConversationID); err != nil {
		return "", pin{}, err
	}
	rooms, err := c.rooms(ctx, matrix.RoomsOptions{Hidden: true, Channels: true})
	if err != nil {
		return "", pin{}, err
	}
	i := slices.IndexFunc(rooms, func(r matrix.Room) bool { return r.ID == in.ConversationID })
	if i < 0 {
		return "", pin{}, &tools.Error{Code: tools.CodeNotFound, Msg: "the Account has no such conversation"}
	}
	room := rooms[i]
	if room.Invite {
		return "", pin{}, &tools.Error{Code: tools.CodeUnavailable, Msg: "this chat is a request: the Owner must accept it in the Reddit app before an answer"}
	}
	names := usernames(room)
	if len(names) == 0 {
		if names, err = c.senders(ctx, room.ID); err != nil {
			return "", pin{}, err
		}
	}
	target := "to members that Reddit does not name"
	if len(names) > 0 {
		target = "to u/" + strings.Join(names, ", u/")
	}
	if room.MemberCount > 2 || len(room.Participants) != 1 {
		target += fmt.Sprintf(" (%d members)", room.MemberCount)
	}
	if room.Name != "" {
		target += fmt.Sprintf(" in the chat %q", room.Name)
	}
	return fmt.Sprintf("message %s\n\n%s", target, in.Text), pin{Conversation: room.ID}, nil
}

// senders returns who else wrote in the latest messages of a chat. Reddit sends
// no member list for a chat with a title.
func (c *call) senders(ctx context.Context, id string) ([]string, error) {
	var names []string
	err := c.do(ctx, "matrix.Messages", func(ctx context.Context, _ *gql.Client) error {
		page, err := c.sess.Matrix().Messages(ctx, id, "", messagesPage)
		if err != nil {
			return err
		}
		names = nil
		for _, m := range page.Messages {
			if !m.Own && m.Sender != "" && !slices.Contains(names, m.Sender) {
				names = append(names, m.Sender)
			}
		}
		return nil
	})
	return names, err
}

func sendMessage(ctx context.Context, c *call, in sendMessageIn, p pin) (Sent, error) {
	if in.To == "" {
		out := Sent{ConversationID: p.Conversation}
		txn := "$local." + rand.Text()
		err := c.do(ctx, "matrix.SendText", func(ctx context.Context, _ *gql.Client) (err error) {
			out.MessageID, err = c.sess.Matrix().SendText(ctx, p.Conversation, in.Text, txn)
			return err
		})
		return out, err
	}
	var res *inbox.SendResult
	err := c.do(ctx, "SendMessageToUser", func(ctx context.Context, gc *gql.Client) (err error) {
		res, err = inbox.SendToUserID(ctx, gc, p.User, in.Subject, in.Text)
		return err
	})
	if err != nil {
		return Sent{}, err
	}
	return Sent{ConversationID: res.RoomID}, nil
}

// recipient finds the user name and fails when they do not accept chats.
func (c *call) recipient(ctx context.Context, name string) (*model.MessagingData, error) {
	var who *model.MessagingData
	err := c.do(ctx, "QueryUserMessagingDataByName", func(ctx context.Context, gc *gql.Client) (err error) {
		who, err = inbox.MessagingData(ctx, gc, name)
		return err
	})
	if err != nil {
		return nil, err
	}
	if !who.IsAcceptingChats {
		return nil, &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("u/%s does not accept chats from this account", users.Normalize(name))}
	}
	return who, nil
}

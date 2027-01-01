package telegram

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	messagesTool       = "telegram_get_messages"
	messageTool        = "telegram_get_message"
	searchMessagesTool = "telegram_search_messages"
)

type messagesIn struct {
	Common
	Chat      string `json:"chat" jsonschema:"chat id, @username or t.me link"`
	Topic     int    `json:"topic,omitempty" jsonschema:"id of a forum topic"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments, for older messages"`
}

type messagesOut struct {
	Untrusted     bool      `json:"untrusted"`
	Messages      []Message `json:"messages"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) messagesTool() server.Tool {
	return addTool(a, toolsetDM, messagesTool, messagesDescription, nil, func(ctx context.Context, c *call, in messagesIn) (messagesOut, error) {
		tok, err := readPageToken(in.PageToken, messagesTool, in.Chat, strconv.Itoa(in.Topic))
		if err != nil {
			return messagesOut{}, err
		}
		id, _, err := c.chatID(ctx, in.Chat)
		if err != nil {
			return messagesOut{}, err
		}
		page, err := c.messages(ctx, id, gotelegram.MessagesOptions{Topic: in.Topic, Cursor: tok.Cursor})
		if err != nil {
			return messagesOut{}, err
		}
		return messagesOut{Untrusted: true, Messages: newMessages(page.Messages, a.limits.BodyCut), NextPageToken: tok.next(page.Next)}, nil
	})
}

func (c *call) messages(ctx context.Context, id gotelegram.ChatID, o gotelegram.MessagesOptions) (*gotelegram.MessagePage, error) {
	page, err := get(ctx, c, "Messages", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.MessagePage, error) {
		return sess.Messages(ctx, id, o)
	})
	if err != nil {
		return nil, err
	}
	return page, c.hideAll(ctx, page.Messages)
}

type messageIn struct {
	Common
	Chat      string `json:"chat" jsonschema:"chat id, @username or t.me link; a link to a message needs no message_id"`
	MessageID int    `json:"message_id,omitempty" jsonschema:"id of the message in the chat"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments, for older replies"`
}

type messageOut struct {
	Untrusted bool `json:"untrusted"`
	// Message is present on the first page only.
	Message       *Message  `json:"message,omitempty"`
	Replies       []Message `json:"replies"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) messageTool() server.Tool {
	return addTool(a, toolsetDM, messageTool, messageDescription, nil, func(ctx context.Context, c *call, in messageIn) (messageOut, error) {
		tok, err := readPageToken(in.PageToken, messageTool, in.Chat, strconv.Itoa(in.MessageID))
		if err != nil {
			return messageOut{}, err
		}
		chat, id, err := c.locate(ctx, in.Chat, in.MessageID)
		if err != nil {
			return messageOut{}, err
		}
		out := messageOut{Untrusted: true, Replies: []Message{}}
		if tok.Cursor == "" {
			m, err := c.message(ctx, chat, id)
			if err != nil {
				return messageOut{}, err
			}
			out.Message = new(newMessage(*m, a.limits.BodyCut))
			// Telegram refuses the thread of a message without one.
			if m.Replies == 0 {
				return out, nil
			}
		}
		page, err := get(ctx, c, "Replies", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.MessagePage, error) {
			return sess.Replies(ctx, chat, id, gotelegram.MessagesOptions{Cursor: tok.Cursor})
		})
		if err != nil {
			return messageOut{}, err
		}
		if err := c.hideAll(ctx, page.Messages); err != nil {
			return messageOut{}, err
		}
		out.Replies, out.NextPageToken = newMessages(page.Messages, a.limits.BodyCut), tok.next(page.Next)
		return out, nil
	})
}

// locate returns the chat and the message that the arguments name. A link in
// ref can give the message.
func (c *call) locate(ctx context.Context, ref string, messageID int) (gotelegram.ChatID, int, error) {
	chat, linked, err := c.chatID(ctx, ref)
	if err != nil {
		return 0, 0, err
	}
	id := cmp.Or(messageID, linked)
	if id == 0 {
		return 0, 0, errNoMessage
	}
	return chat, id, nil
}

var errNoMessage = tools.Invalid("give message_id, or a link to a message")

func (c *call) message(ctx context.Context, chat gotelegram.ChatID, id int) (*gotelegram.Message, error) {
	m, err := get(ctx, c, "Message", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.Message, error) {
		return sess.Message(ctx, chat, id)
	})
	if err != nil {
		return nil, err
	}
	return m, c.hide(ctx, m)
}

type searchMessagesIn struct {
	Common
	Query     string `json:"query,omitempty" jsonschema:"words to find; a search in one chat can leave it out and use from or a date"`
	Chat      string `json:"chat,omitempty" jsonschema:"chat id, @username or t.me link; default: all chats"`
	From      string `json:"from,omitempty" jsonschema:"chat id or @username of the sender; needs chat"`
	Topic     int    `json:"topic,omitempty" jsonschema:"id of a forum topic; needs chat"`
	Since     string `json:"since,omitempty" jsonschema:"first day, YYYY-MM-DD in UTC"`
	Until     string `json:"until,omitempty" jsonschema:"last day, YYYY-MM-DD in UTC"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

func (a *Adapter) searchMessagesTool() server.Tool {
	return addTool(a, toolsetDM, searchMessagesTool, searchMessagesDescription, nil, searchMessages)
}

func searchMessages(ctx context.Context, c *call, in searchMessagesIn) (messagesOut, error) {
	if in.Chat == "" && (in.From != "" || in.Topic != 0) {
		return messagesOut{}, tools.Invalid("from and topic need chat")
	}
	tok, err := readPageToken(in.PageToken, searchMessagesTool, in.Query, in.Chat, in.From, strconv.Itoa(in.Topic), in.Since, in.Until)
	if err != nil {
		return messagesOut{}, err
	}
	o := gotelegram.SearchOptions{Topic: in.Topic}
	if o.Since, err = date("since", in.Since); err != nil {
		return messagesOut{}, err
	}
	if o.Until, err = date("until", in.Until); err != nil {
		return messagesOut{}, err
	}
	if !o.Until.IsZero() {
		o.Until = o.Until.Add(24*time.Hour - time.Second)
	}
	var list []gotelegram.Message
	var next string
	if in.Chat == "" {
		list, next, err = c.hits(ctx, tok.Cursor, func(ctx context.Context, cursor string, limit int) (*gotelegram.MessagePage, error) {
			o.Cursor, o.Limit = cursor, limit
			return get(ctx, c, "Search", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.MessagePage, error) {
				return sess.Search(ctx, in.Query, o)
			})
		})
	} else {
		var id gotelegram.ChatID
		if id, _, err = c.chatID(ctx, in.Chat); err != nil {
			return messagesOut{}, err
		}
		if in.From != "" {
			if o.From, _, err = c.chatID(ctx, in.From); err != nil {
				return messagesOut{}, err
			}
		}
		list, next, err = c.searchChat(ctx, id, in.Query, tok.Cursor, o)
	}
	if err != nil {
		return messagesOut{}, err
	}
	return messagesOut{Untrusted: true, Messages: newMessages(list, c.a.limits.BodyCut), NextPageToken: tok.next(next)}, nil
}

func (c *call) searchChat(ctx context.Context, id gotelegram.ChatID, query, cursor string, o gotelegram.SearchOptions) (list []gotelegram.Message, next string, err error) {
	return c.hits(ctx, cursor, func(ctx context.Context, cursor string, limit int) (*gotelegram.MessagePage, error) {
		o.Cursor, o.Limit = cursor, limit
		return get(ctx, c, "SearchChat", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.MessagePage, error) {
			return sess.SearchChat(ctx, id, query, o)
		})
	})
}

// date reads a day, or returns the zero time for an empty text.
func date(arg, text string) (time.Time, error) {
	if text = strings.TrimSpace(text); text == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return time.Time{}, tools.Invalid(arg + " is not a day in the form YYYY-MM-DD")
	}
	return t, nil
}

package telegram

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	chatsTool   = "telegram_list_chats"
	chatTool    = "telegram_get_chat"
	membersTool = "telegram_list_members"
	topicsTool  = "telegram_list_topics"
)

// Chat is one entry of the chat list.
type Chat struct {
	Peer
	Unread         int `json:"unread"`
	UnreadMentions int `json:"unread_mentions,omitzero"`
	// MarkedUnread is true when the Owner marked the chat as unread by hand.
	MarkedUnread bool     `json:"marked_unread,omitzero"`
	Pinned       bool     `json:"pinned,omitzero"`
	Muted        bool     `json:"muted,omitzero"`
	Archived     bool     `json:"archived,omitzero"`
	LastMessage  *Message `json:"last_message,omitempty"`
}

type chatsIn struct {
	Common
	Folder     string `json:"folder,omitempty" jsonschema:"title of a chat folder; a title that does not exist fails and names the ones that do"`
	Archived   bool   `json:"archived,omitempty" jsonschema:"list the archive in place of the main list"`
	UnreadOnly bool   `json:"unread_only,omitempty" jsonschema:"only the chats with unread messages"`
	PageToken  string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type chatsOut struct {
	Untrusted     bool   `json:"untrusted"`
	Chats         []Chat `json:"chats"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func (a *Adapter) chatsTool() server.Tool {
	return addTool(a, toolsetDM, chatsTool, chatsDescription, nil, func(ctx context.Context, c *call, in chatsIn) (chatsOut, error) {
		if in.Archived && in.Folder != "" {
			return chatsOut{}, tools.Invalid("give either folder or archived")
		}
		tok, err := readPageToken(in.PageToken, chatsTool, in.Folder, strconv.FormatBool(in.Archived), strconv.FormatBool(in.UnreadOnly))
		if err != nil {
			return chatsOut{}, err
		}
		if in.Folder != "" && tok.Folder == 0 {
			if tok.Folder, err = c.folder(ctx, in.Folder); err != nil {
				return chatsOut{}, err
			}
		}
		page, err := get(ctx, c, "Chats", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.ChatPage, error) {
			return sess.Chats(ctx, gotelegram.ChatsOptions{Archived: in.Archived, Folder: tok.Folder, UnreadOnly: in.UnreadOnly, Cursor: tok.Cursor})
		})
		if err != nil {
			return chatsOut{}, err
		}
		out := chatsOut{Untrusted: true, Chats: []Chat{}, NextPageToken: tok.next(page.Next)}
		var last []*gotelegram.Message
		for _, ch := range page.Chats {
			if ch.LastMessage != nil {
				last = append(last, ch.LastMessage)
			}
		}
		if err := c.hide(ctx, last...); err != nil {
			return chatsOut{}, err
		}
		for _, ch := range page.Chats {
			out.Chats = append(out.Chats, newChat(ch, a.limits.BodyCut))
		}
		return out, nil
	})
}

func newChat(ch gotelegram.Chat, bodyCut int) Chat {
	out := Chat{
		Peer: newPeer(ch.Peer), Unread: ch.Unread, UnreadMentions: ch.UnreadMentions, MarkedUnread: ch.MarkedUnread,
		Pinned: ch.Pinned, Muted: ch.Muted, Archived: ch.Archived,
	}
	if ch.LastMessage != nil {
		out.LastMessage = new(newMessage(*ch.LastMessage, bodyCut))
	}
	return out
}

// folder returns the id of the chat folder with title.
func (c *call) folder(ctx context.Context, title string) (int, error) {
	folders, err := get(ctx, c, "Folders", func(ctx context.Context, sess *gotelegram.Session) ([]gotelegram.Folder, error) {
		return sess.Folders(ctx)
	})
	if err != nil {
		return 0, err
	}
	i := slices.IndexFunc(folders, func(f gotelegram.Folder) bool { return strings.EqualFold(f.Title, title) })
	if i >= 0 {
		return folders[i].ID, nil
	}
	titles := []string{}
	for _, f := range folders {
		titles = append(titles, f.Title)
	}
	return 0, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("the Account has no chat folder %q, only %q", title, titles)}
}

// target finds the chat of ref and reads its current name.
func (c *call) target(ctx context.Context, ref string) (*gotelegram.Target, error) {
	return get(ctx, c, "Resolve", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.Target, error) {
		return sess.Resolve(ctx, ref)
	})
}

// chatID returns the chat of ref, and the message when ref links to one. It
// sends nothing for an id.
func (c *call) chatID(ctx context.Context, ref string) (gotelegram.ChatID, int, error) {
	if id, err := strconv.ParseInt(strings.TrimSpace(ref), 10, 64); err == nil {
		return gotelegram.ChatID(id), 0, nil
	}
	t, err := c.target(ctx, ref)
	if err != nil {
		return 0, 0, err
	}
	return t.Peer.ID, t.MessageID, nil
}

type chatIn struct {
	Common
	Chat string `json:"chat" jsonschema:"chat id, @username or t.me link"`
}

type chatOut struct {
	Untrusted bool        `json:"untrusted"`
	Chat      ChatDetails `json:"chat"`
}

// ChatDetails describes a chat, a channel or a user.
type ChatDetails struct {
	Peer
	// About is the description of a chat or the bio of a user.
	About  string `json:"about,omitempty"`
	Joined bool   `json:"joined,omitzero"`
	// Role is the role of the Account: creator or admin, or absent.
	Role   string `json:"role,omitempty"`
	Admins int    `json:"admins,omitzero"`
	Online int    `json:"online,omitzero"`
	Unread int    `json:"unread,omitzero"`
	// LinkedChatID is the discussion group of a channel, or the channel of a
	// discussion group.
	LinkedChatID    string `json:"linked_chat_id,omitempty"`
	PinnedMessageID int    `json:"pinned_message_id,omitzero"`
	SlowModeSeconds int    `json:"slow_mode_seconds,omitzero"`
	CanViewMembers  bool   `json:"can_view_members,omitzero"`
	CanViewStats    bool   `json:"can_view_stats,omitzero"`
	CommonChats     int    `json:"common_chats,omitzero"`
	Blocked         bool   `json:"blocked,omitzero"`
}

func (a *Adapter) chatTool() server.Tool {
	return addTool(a, toolsetDM, chatTool, chatDescription, nil, func(ctx context.Context, c *call, in chatIn) (chatOut, error) {
		id, _, err := c.chatID(ctx, in.Chat)
		if err != nil {
			return chatOut{}, err
		}
		d, err := c.details(ctx, id)
		if err != nil {
			return chatOut{}, err
		}
		about, _ := tools.Cut(d.About, a.limits.BodyCut)
		return chatOut{Untrusted: true, Chat: ChatDetails{
			Peer: newPeer(d.Peer), About: about, Joined: d.Joined, Role: d.Role, Admins: d.Admins, Online: d.Online, Unread: d.Unread,
			LinkedChatID: idText(d.LinkedChat), PinnedMessageID: d.PinnedMessage, SlowModeSeconds: d.SlowMode,
			CanViewMembers: d.CanViewMembers, CanViewStats: d.CanViewStats, CommonChats: d.CommonChats, Blocked: d.Blocked,
		}}, nil
	})
}

func (c *call) details(ctx context.Context, id gotelegram.ChatID) (*gotelegram.ChatDetails, error) {
	return get(ctx, c, "Chat", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.ChatDetails, error) {
		return sess.Chat(ctx, id)
	})
}

type membersIn struct {
	Common
	Chat       string `json:"chat" jsonschema:"chat id, @username or t.me link of a group"`
	Query      string `json:"query,omitempty" jsonschema:"find members by name"`
	AdminsOnly bool   `json:"admins_only,omitempty" jsonschema:"only the creator and the administrators"`
	PageToken  string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type membersOut struct {
	Untrusted     bool     `json:"untrusted"`
	Members       []Member `json:"members"`
	Total         int      `json:"total,omitzero"`
	NextPageToken string   `json:"next_page_token,omitempty"`
}

// Member is one member of a group or a channel.
type Member struct {
	Peer
	// Role is creator, admin, or absent for an ordinary member.
	Role     string `json:"role,omitempty"`
	Title    string `json:"title,omitempty"`
	JoinedAt string `json:"joined_at,omitempty"`
}

func (a *Adapter) membersTool() server.Tool {
	return addTool(a, toolsetDM, membersTool, membersDescription, nil, func(ctx context.Context, c *call, in membersIn) (membersOut, error) {
		tok, err := readPageToken(in.PageToken, membersTool, in.Chat, in.Query, strconv.FormatBool(in.AdminsOnly))
		if err != nil {
			return membersOut{}, err
		}
		id, _, err := c.chatID(ctx, in.Chat)
		if err != nil {
			return membersOut{}, err
		}
		page, err := get(ctx, c, "Members", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.MemberPage, error) {
			return sess.Members(ctx, id, gotelegram.MembersOptions{Query: in.Query, Admins: in.AdminsOnly, Limit: 50, Cursor: tok.Cursor})
		})
		if err != nil {
			return membersOut{}, err
		}
		out := membersOut{Untrusted: true, Members: []Member{}, Total: page.Total, NextPageToken: tok.next(page.Next)}
		for _, m := range page.Members {
			out.Members = append(out.Members, Member{Peer: newPeer(m.Peer), Role: m.Role, Title: m.Title, JoinedAt: tools.TimeString(m.Joined)})
		}
		return out, nil
	})
}

type topicsIn struct {
	Common
	Chat      string `json:"chat" jsonschema:"chat id, @username or t.me link of a forum"`
	Query     string `json:"query,omitempty" jsonschema:"find topics by title"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type topicsOut struct {
	Untrusted     bool    `json:"untrusted"`
	Topics        []Topic `json:"topics"`
	NextPageToken string  `json:"next_page_token,omitempty"`
}

// Topic is one topic of a forum.
type Topic struct {
	ID             int      `json:"id"`
	Title          string   `json:"title"`
	CreatedAt      string   `json:"created_at,omitempty"`
	Pinned         bool     `json:"pinned,omitzero"`
	Closed         bool     `json:"closed,omitzero"`
	Hidden         bool     `json:"hidden,omitzero"`
	Unread         int      `json:"unread"`
	UnreadMentions int      `json:"unread_mentions,omitzero"`
	LastMessage    *Message `json:"last_message,omitempty"`
}

func (a *Adapter) topicsTool() server.Tool {
	return addTool(a, toolsetDM, topicsTool, topicsDescription, nil, func(ctx context.Context, c *call, in topicsIn) (topicsOut, error) {
		tok, err := readPageToken(in.PageToken, topicsTool, in.Chat, in.Query)
		if err != nil {
			return topicsOut{}, err
		}
		id, _, err := c.chatID(ctx, in.Chat)
		if err != nil {
			return topicsOut{}, err
		}
		page, err := get(ctx, c, "Topics", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.TopicPage, error) {
			return sess.Topics(ctx, id, gotelegram.TopicsOptions{Query: in.Query, Cursor: tok.Cursor})
		})
		if err != nil {
			return topicsOut{}, err
		}
		out := topicsOut{Untrusted: true, Topics: []Topic{}, NextPageToken: tok.next(page.Next)}
		var last []*gotelegram.Message
		for _, t := range page.Topics {
			if t.LastMessage != nil {
				last = append(last, t.LastMessage)
			}
		}
		if err := c.hide(ctx, last...); err != nil {
			return topicsOut{}, err
		}
		for _, t := range page.Topics {
			topic := Topic{
				ID: t.ID, Title: t.Title, CreatedAt: tools.TimeString(t.Created), Pinned: t.Pinned, Closed: t.Closed, Hidden: t.Hidden,
				Unread: t.Unread, UnreadMentions: t.UnreadMentions,
			}
			if t.LastMessage != nil {
				topic.LastMessage = new(newMessage(*t.LastMessage, a.limits.BodyCut))
			}
			out.Topics = append(out.Topics, topic)
		}
		return out, nil
	})
}

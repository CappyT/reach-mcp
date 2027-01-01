package telegram

import (
	"time"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// Peer is a user, a bot, a group or a channel.
type Peer struct {
	ID string `json:"id,omitempty"`
	// Type is user, bot, group, supergroup or channel.
	Type     string `json:"type,omitempty"`
	Name     string `json:"name,omitempty"`
	Username string `json:"username,omitempty"`
	Members  int    `json:"members,omitzero"`
	Verified bool   `json:"verified,omitzero"`
	// Scam is true when Telegram marks the peer as scam or as fake.
	Scam    bool `json:"scam,omitzero"`
	Deleted bool `json:"deleted,omitzero"`
	// Forum is true for a supergroup with topics.
	Forum bool `json:"forum,omitzero"`
}

// Message is one message of a chat or one post of a channel.
type Message struct {
	ID     int    `json:"id"`
	ChatID string `json:"chat_id"`
	// Chat names the chat of a result from a search in all chats.
	Chat *Peer `json:"chat,omitempty"`
	// Sender is absent when the channel or the group itself is the sender.
	Sender *Peer  `json:"sender,omitempty"`
	Own    bool   `json:"own"`
	SentAt string `json:"sent_at,omitempty"`
	// EditedAt is absent for a message that nobody changed.
	EditedAt      string `json:"edited_at,omitempty"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	// Links are the addresses behind formatted words of the text.
	Links []Link `json:"links,omitempty"`
	// Event names what a service message reports, such as chatAddUser.
	Event string `json:"event,omitempty"`
	Media *Media `json:"media,omitempty"`
	// AlbumID is the same for the pictures that were sent together.
	AlbumID       int64      `json:"album_id,omitzero"`
	ReplyTo       *ReplyTo   `json:"reply_to,omitempty"`
	ForwardedFrom *Forward   `json:"forwarded_from,omitempty"`
	Topic         int        `json:"topic,omitzero"`
	Author        string     `json:"author,omitempty"`
	Views         int        `json:"views,omitzero"`
	Forwards      int        `json:"forwards,omitzero"`
	Replies       int        `json:"replies,omitzero"`
	Reactions     []Reaction `json:"reactions,omitempty"`
	Pinned        bool       `json:"pinned,omitzero"`
	URL           string     `json:"url,omitempty"`
}

// Link is the address behind a formatted word.
type Link struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// Media describes an attachment without its content.
type Media struct {
	// Kind is a type such as photo, video, voice, document, link or poll.
	Kind     string `json:"kind"`
	FileName string `json:"file_name,omitempty"`
	MIMEType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size,omitzero"`
	Width    int    `json:"width,omitzero"`
	Height   int    `json:"height,omitzero"`
	Duration int    `json:"duration_seconds,omitzero"`
	Title    string `json:"title,omitempty"`
	Text     string `json:"text,omitempty"`
	URL      string `json:"url,omitempty"`
	// Options are the answers of a poll or the items of a checklist.
	Options      []Option `json:"options,omitempty"`
	Latitude     float64  `json:"latitude,omitzero"`
	Longitude    float64  `json:"longitude,omitzero"`
	SelfDestruct bool     `json:"self_destruct,omitzero"`
}

// Option is one answer of a poll or one item of a checklist.
type Option struct {
	Text   string `json:"text"`
	Votes  int    `json:"votes,omitzero"`
	Chosen bool   `json:"chosen,omitzero"`
}

// ReplyTo names the message that another one answers.
type ReplyTo struct {
	MessageID int `json:"message_id,omitzero"`
	// ChatID is set when the answered message is in another chat.
	ChatID string `json:"chat_id,omitempty"`
	Quote  string `json:"quote,omitempty"`
}

// Forward is the origin of a forwarded message.
type Forward struct {
	Peer
	SentAt    string `json:"sent_at,omitempty"`
	MessageID int    `json:"message_id,omitzero"`
}

// Reaction counts one reaction of a message.
type Reaction struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
}

func newPeer(p gotelegram.Peer) Peer {
	return Peer{
		ID: idText(p.ID), Type: string(p.Kind), Name: p.Name, Username: p.Username, Members: p.Members,
		Verified: p.Verified, Scam: p.Scam, Deleted: p.Deleted, Forum: p.Forum,
	}
}

func newPeers(list []gotelegram.Peer) []Peer {
	out := make([]Peer, 0, len(list))
	for _, p := range list {
		out = append(out, newPeer(p))
	}
	return out
}

// idText returns "" for 0, which stands for no chat.
func idText(id gotelegram.ChatID) string {
	if id == 0 {
		return ""
	}
	return id.String()
}

func newMessages(list []gotelegram.Message, bodyCut int) []Message {
	out := make([]Message, 0, len(list))
	for _, m := range list {
		out = append(out, newMessage(m, bodyCut))
	}
	return out
}

func newMessage(m gotelegram.Message, bodyCut int) Message {
	out := Message{
		ID: m.ID, ChatID: m.Chat.String(), Own: m.Own,
		SentAt: tools.TimeString(m.Date), EditedAt: tools.TimeString(m.Edited), Event: m.Service,
		AlbumID: m.Album, Topic: m.Topic, Author: m.Author, Views: m.Views, Forwards: m.Forwards,
		Replies: m.Replies, Reactions: newReactions(m.Reactions), Pinned: m.Pinned, URL: m.URL,
	}
	// The id of a group or a channel is negative.
	if m.Sender.ID != m.Chat || m.Chat > 0 {
		out.Sender = new(newPeer(m.Sender))
	}
	if m.In != nil {
		out.Chat = new(newPeer(*m.In))
		out.Chat.ID = ""
	}
	out.Text, out.TextTruncated = tools.Cut(m.Text, bodyCut)
	for _, l := range m.Links {
		out.Links = append(out.Links, Link(l))
	}
	if m.Media != nil {
		out.Media = new(newMedia(*m.Media, bodyCut))
	}
	if r := m.ReplyTo; r != nil {
		quote, _ := tools.Cut(r.Quote, bodyCut)
		out.ReplyTo = &ReplyTo{MessageID: r.MessageID, ChatID: idText(r.Chat), Quote: quote}
	}
	if f := m.Forward; f != nil {
		out.ForwardedFrom = &Forward{Peer: newPeer(f.From), SentAt: tools.TimeString(f.Date), MessageID: f.MessageID}
	}
	return out
}

func newMedia(m gotelegram.Media, bodyCut int) Media {
	out := Media{
		Kind: m.Kind, FileName: m.Name, MIMEType: m.MIME, Size: m.Size, Width: m.Width, Height: m.Height, Duration: m.Duration,
		Title: m.Title, URL: m.URL, Latitude: m.Latitude, Longitude: m.Longitude, SelfDestruct: m.SelfDestruct,
	}
	out.Text, _ = tools.Cut(m.Text, bodyCut)
	for _, o := range m.Options {
		out.Options = append(out.Options, Option(o))
	}
	return out
}

func newReactions(list []gotelegram.Reaction) []Reaction {
	var out []Reaction
	for _, r := range list {
		out = append(out, Reaction{Emoji: r.Emoji, Count: r.Count})
	}
	return out
}

// day formats t as YYYY-MM-DD in UTC.
func day(t time.Time) string { return t.UTC().Format(time.DateOnly) }

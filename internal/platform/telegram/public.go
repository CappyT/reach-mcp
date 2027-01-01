package telegram

import (
	"context"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// The tools in this file and in stats.go are in the Toolset read, so a Client
// without the Toolset dm must learn nothing about a private chat from them.

const (
	searchTool  = "telegram_search"
	channelTool = "telegram_get_channel"

	siteURL = "https://t.me/"

	// searchLimit is the size of the only page of a directory search.
	searchLimit = 50
)

type searchIn struct {
	Common
	Query string `json:"query" jsonschema:"name or username, or a part of it"`
}

type searchOut struct {
	Untrusted bool   `json:"untrusted"`
	Results   []Peer `json:"results"`
}

func (a *Adapter) searchTool() server.Tool {
	return addTool(a, toolsetRead, searchTool, searchDescription, nil, func(ctx context.Context, c *call, in searchIn) (searchOut, error) {
		found, err := get(ctx, c, "SearchPublic", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.PublicResults, error) {
			return sess.SearchPublic(ctx, in.Query, searchLimit)
		})
		if err != nil {
			return searchOut{}, err
		}
		out := searchOut{Untrusted: true, Results: []Peer{}}
		for _, p := range found.Known {
			// A known user is a contact or a private chat, under the name that the
			// Owner saved.
			if p.Username != "" && p.Kind != gotelegram.KindUser {
				out.Results = append(out.Results, newPeer(publicPeer(p)))
			}
		}
		for _, p := range found.Public {
			if p.Username != "" {
				out.Results = append(out.Results, newPeer(publicPeer(p)))
			}
		}
		return out, nil
	})
}

// publicPeer leaves out the name of a contact, which the Owner chose.
func publicPeer(p gotelegram.Peer) gotelegram.Peer {
	if p.Contact {
		p.Name = ""
	}
	return p
}

// publicChannel finds the channel of ref and refuses everything that is not a
// public channel. It refuses an id before the lookup, because the answer would
// tell whether the Account knows the chat.
func (c *call) publicChannel(ctx context.Context, ref string) (*gotelegram.Target, error) {
	r, err := gotelegram.ParseRef(ref)
	if err != nil {
		return nil, err
	}
	if r.Username == "" {
		return nil, tools.Invalid("name a public channel by its @username or by a t.me link with the username")
	}
	t, err := c.target(ctx, ref)
	if err != nil {
		return nil, err
	}
	if t.Peer.Kind != gotelegram.KindChannel || t.Peer.Username == "" {
		return nil, &tools.Error{Code: tools.CodeUnavailable, Msg: "this is not a public channel, and this tool reads public channels only"}
	}
	return t, nil
}

type channelIn struct {
	Common
	Channel   string `json:"channel" jsonschema:"@username or t.me link of a public channel"`
	Query     string `json:"query,omitempty" jsonschema:"only the posts with these words"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments, for older posts"`
}

type channelOut struct {
	Untrusted bool `json:"untrusted"`
	// Channel is present on the first page only.
	Channel       *Channel  `json:"channel,omitempty"`
	Posts         []Message `json:"posts"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

// Channel describes a public channel.
type Channel struct {
	Username    string `json:"username"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	About       string `json:"about,omitempty"`
	Subscribers int    `json:"subscribers"`
	Verified    bool   `json:"verified,omitzero"`
	// Scam is true when Telegram marks the channel as scam or as fake.
	Scam bool `json:"scam,omitzero"`
	// Role is the role of the Account: creator or admin, or absent.
	Role string `json:"role,omitempty"`
}

func (a *Adapter) channelTool() server.Tool {
	return addTool(a, toolsetRead, channelTool, channelDescription, nil, getChannel)
}

func getChannel(ctx context.Context, c *call, in channelIn) (channelOut, error) {
	tok, err := readPageToken(in.PageToken, channelTool, in.Channel, in.Query)
	if err != nil {
		return channelOut{}, err
	}
	t, err := c.publicChannel(ctx, in.Channel)
	if err != nil {
		return channelOut{}, err
	}
	out := channelOut{Untrusted: true}
	if tok.Cursor == "" {
		d, err := c.details(ctx, t.Peer.ID)
		if err != nil {
			return channelOut{}, err
		}
		about, _ := tools.Cut(d.About, c.a.limits.BodyCut)
		out.Channel = &Channel{
			Username: t.Peer.Username, URL: siteURL + t.Peer.Username, Name: d.Name, About: about, Subscribers: d.Members,
			Verified: d.Verified, Scam: d.Scam, Role: d.Role,
		}
	}
	var list []gotelegram.Message
	var next string
	if in.Query == "" {
		page, err := c.messages(ctx, t.Peer.ID, gotelegram.MessagesOptions{Cursor: tok.Cursor})
		if err != nil {
			return channelOut{}, err
		}
		list, next = page.Messages, page.Next
	} else if list, next, err = c.searchChat(ctx, t.Peer.ID, in.Query, tok.Cursor, gotelegram.SearchOptions{}); err != nil {
		return channelOut{}, err
	}
	for i := range list {
		list[i].Sender = publicPeer(list[i].Sender)
		if f := list[i].Forward; f != nil {
			f.From = publicPeer(f.From)
		}
	}
	out.Posts, out.NextPageToken = newMessages(list, c.a.limits.BodyCut), tok.next(next)
	return out, nil
}

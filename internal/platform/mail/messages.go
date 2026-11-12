package mail

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/mail"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxMessageIDs = 10
	// maxBodyValueBytes is the most that Stalwart returns of one body part.
	maxBodyValueBytes = 256 << 10
)

type messagesIn struct {
	Common
	IDs    []string `json:"ids" jsonschema:"message ids from mail_search, 1 to 10"`
	Offset int      `json:"offset,omitempty" jsonschema:"character offset into the text of every message; default 0"`
}

// Message is one message with its text. Every string in it except id and
// mailbox comes from a third party.
type Message struct {
	Item
	Cc              []Address `json:"cc,omitempty"`
	ReplyTo         []Address `json:"reply_to,omitempty"`
	ListUnsubscribe []string  `json:"list_unsubscribe,omitempty"`
	Text            string    `json:"text"`
	TextTruncated   bool      `json:"text_truncated"`
	NextOffset      int       `json:"next_offset,omitempty"`
	Links           []string  `json:"links,omitempty"`
}

type messagesOut struct {
	Messages []Message `json:"messages"`
}

func (a *Adapter) messagesTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "mail_get_messages",
		Description: getMessagesDescription,
		Toolset:     toolsetRead,
		Shape: func(t *mcp.Tool) {
			s := server.SchemaFor[messagesIn]()
			s.Properties["ids"].MinItems = new(1)
			s.Properties["ids"].MaxItems = new(maxMessageIDs)
			s.Properties["offset"].Minimum = new(0.0)
			t.InputSchema = s
		},
	}
	return addTool(a, spec, a.getMessages)
}

func (a *Adapter) getMessages(ctx context.Context, c *call, in messagesIn) (messagesOut, error) {
	out := messagesOut{Messages: []Message{}}
	if len(in.IDs) < 1 || len(in.IDs) > maxMessageIDs {
		return out, tools.Invalid("ids must hold 1 to 10 message ids")
	}
	if in.Offset < 0 {
		return out, tools.Invalid("offset must be 0 or more")
	}
	var boxes mailboxIndex
	var got mail.GetResult
	err := c.run(ctx, mail.Capability, func(ctx context.Context, t target, d stalwart.Doer) error {
		r := &jmap.Request{}
		mb := mail.AddMailboxGet(r, t.AccountID)
		g := mail.AddEmailGet(r, t.AccountID, mail.GetArgs{
			IDs:                 in.IDs,
			FetchTextBodyValues: true,
			FetchHTMLBodyValues: true,
			MaxBodyValueBytes:   maxBodyValueBytes,
		})
		resp, err := d.Do(ctx, r)
		if err != nil {
			return err
		}
		var boxList mail.MailboxGetResult
		if err := resp.Decode(mb, &boxList); err != nil {
			return inMethod("Mailbox/get", err)
		}
		if err := resp.Decode(g, &got); err != nil {
			return inMethod("Email/get", err)
		}
		boxes = newMailboxIndex(boxList.List)
		return nil
	})
	if len(in.IDs) > 1 && errors.Is(err, jmap.ErrTooLarge) {
		return out, tools.Invalid("the messages are too large to read together, read them one id at a time")
	}
	if err != nil {
		return out, err
	}
	if len(got.NotFound) > 0 {
		return out, &tools.Error{Code: tools.CodeNotFound, Msg: "message " + strings.Join(got.NotFound, ", ")}
	}
	byID := make(map[string]mail.Email, len(got.List))
	for _, e := range got.List {
		byID[e.ID] = e
	}
	for _, id := range in.IDs {
		if e, ok := byID[id]; ok {
			out.Messages = append(out.Messages, newMessage(e, boxes, in.Offset, a.limits.BodyCut))
		}
	}
	return out, nil
}

func newMessage(e mail.Email, boxes mailboxIndex, offset, bodyCut int) Message {
	text, links, stalwartCut := readBody(e)
	rest := skipRunes(text, offset)
	shown, cut := tools.Cut(rest, bodyCut)
	m := Message{
		Item:            newItem(e, boxes),
		Cc:              addresses(e.Cc),
		ReplyTo:         addresses(e.ReplyTo),
		ListUnsubscribe: e.ListUnsubscribe,
		Text:            shown,
		TextTruncated:   cut || stalwartCut,
		Links:           links,
	}
	if cut {
		m.NextOffset = offset + utf8.RuneCountInString(shown)
	}
	return m
}

// readBody returns the text of a message, its links, and whether Stalwart cut
// a body value that the text or the links come from. The text is the
// text/plain part when there is one, else the HTML part as plain text. The
// links come from the HTML part when there is one, else from the plain text.
func readBody(e mail.Email) (text string, links []string, stalwartCut bool) {
	plain, plainParts, plainCut := bodyParts(e, e.TextBody, "text/plain")
	htmlDoc, htmlParts, htmlCut := bodyParts(e, e.HTMLBody, "text/html")
	var htmlText string
	if htmlParts > 0 {
		htmlText, links = htmlToText(htmlDoc)
	}
	if plainParts > 0 {
		text = strings.ReplaceAll(plain, "\r\n", "\n")
	} else {
		text = htmlText
	}
	stalwartCut = plainCut || htmlCut
	if htmlParts == 0 {
		links = textLinks(text)
	}
	return text, links, stalwartCut
}

// bodyParts joins the values of the parts of one content type with a blank
// line, and reports how many parts there were and whether Stalwart cut one.
func bodyParts(e mail.Email, parts []mail.BodyPart, contentType string) (joined string, n int, cut bool) {
	var values []string
	for _, p := range parts {
		if !strings.EqualFold(p.Type, contentType) {
			continue
		}
		n++
		v := e.BodyValues[p.PartID]
		values = append(values, v.Value)
		cut = cut || v.IsTruncated
	}
	return strings.Join(values, "\n\n"), n, cut
}

// skipRunes returns s without its first n characters.
func skipRunes(s string, n int) string {
	for ; n > 0 && s != ""; n-- {
		_, size := utf8.DecodeRuneInString(s)
		s = s[size:]
	}
	return s
}

package telegram

import (
	"context"
	"errors"
	"slices"

	gotelegram "github.com/CappyT/go-telegram"
)

const (
	// serviceChat sends the login codes of Telegram, and codesChat, "Verification
	// Codes", those of other services. A code opens an account of the Owner.
	serviceChat = 777000
	codesChat   = 489000

	codeNote   = "[hidden: a message of a Telegram chat that sends login codes]"
	originNote = "[hidden: the quoted message is not readable, so it can be one of a Telegram chat that sends login codes]"

	// searchPage is the number of hits on a page, and mostHits the most that
	// Telegram gives at once.
	searchPage = 20
	mostHits   = 100
)

func sendsCodes(id gotelegram.ChatID) bool { return id == serviceChat || id == codesChat }

// holdsCode reports whether m comes from a chat that sends codes. The messages
// of codesChat name the other service as their author, so a forward shows the
// chat only in Saved Messages.
func holdsCode(m gotelegram.Message) bool {
	return sendsCodes(m.Chat) || sendsCodes(m.Sender.ID) ||
		m.Forward != nil && (sendsCodes(m.Forward.From.ID) || sendsCodes(m.Forward.SavedFrom))
}

// hide puts a note in place of the content of each message in list that comes
// from a chat that sends codes, and of each quote of such a message. A quote does not
// name its origin, so hide reads the quoted messages that list does not hold.
func (c *call) hide(ctx context.Context, list ...*gotelegram.Message) error {
	type key struct {
		chat gotelegram.ChatID
		id   int
	}
	known, missing := map[key]bool{}, map[gotelegram.ChatID][]int{}
	for _, m := range list {
		known[key{m.Chat, m.ID}] = holdsCode(*m)
	}
	quoted := func(m *gotelegram.Message) (key, bool) {
		if m.ReplyTo == nil || m.ReplyTo.Quote == "" || holdsCode(*m) {
			return key{}, false
		}
		k := key{m.ReplyTo.Chat, m.ReplyTo.MessageID}
		if k.chat == 0 {
			k.chat = m.Chat
		}
		return k, true
	}
	for _, m := range list {
		if k, ok := quoted(m); ok && !sendsCodes(k.chat) && k.id > 0 {
			if _, ok := known[k]; !ok && !slices.Contains(missing[k.chat], k.id) {
				missing[k.chat] = append(missing[k.chat], k.id)
			}
		}
	}
	for chat, ids := range missing {
		found, err := get(ctx, c, "MessagesByID", func(ctx context.Context, sess *gotelegram.Session) ([]gotelegram.Message, error) {
			return sess.MessagesByID(ctx, chat, ids...)
		})
		if err != nil && !errors.Is(err, gotelegram.ErrNotFound) && !errors.Is(err, gotelegram.ErrForbidden) {
			return err
		}
		for _, m := range found {
			known[key{m.Chat, m.ID}] = holdsCode(m)
		}
	}
	for _, m := range list {
		if holdsCode(*m) {
			*m = gotelegram.Message{
				ID: m.ID, Chat: m.Chat, In: m.In, Sender: m.Sender, Own: m.Own, Date: m.Date, Edited: m.Edited,
				Forward: m.Forward, Topic: m.Topic, Pinned: m.Pinned, URL: m.URL, Text: codeNote,
			}
			continue
		}
		k, ok := quoted(m)
		if !ok {
			continue
		}
		note := codeNote
		if !sendsCodes(k.chat) {
			code, read := known[k]
			if read && !code {
				continue
			}
			if !read {
				note = originNote
			}
		}
		m.ReplyTo.Quote = note
	}
	return nil
}

func (c *call) hideAll(ctx context.Context, list []gotelegram.Message) error {
	all := make([]*gotelegram.Message, len(list))
	for i := range list {
		all[i] = &list[i]
	}
	return c.hide(ctx, all...)
}

func hidden(m gotelegram.Message) bool {
	return m.Text == codeNote || m.ReplyTo != nil && (m.ReplyTo.Quote == codeNote || m.ReplyTo.Quote == originNote)
}

// hits returns one page of a search without the messages that hide puts a note
// in, because a hit confirms the words of the query. A missing hit would do the
// same through a short page or through a token, so hits reads on until the page
// is full and ends it behind a hit that it shows.
func (c *call) hits(ctx context.Context, cursor string, search func(ctx context.Context, cursor string, limit int) (*gotelegram.MessagePage, error)) (list []gotelegram.Message, next string, err error) {
	limit := searchPage + 1
	for {
		page, err := search(ctx, cursor, limit)
		if err != nil {
			return nil, "", err
		}
		if err := c.hideAll(ctx, page.Messages); err != nil {
			return nil, "", err
		}
		for i, m := range page.Messages {
			if hidden(m) {
				continue
			}
			if len(list) == searchPage {
				return list, next, nil
			}
			list = append(list, m)
			next = page.After(i)
		}
		if page.Next == "" {
			return list, "", nil
		}
		cursor, limit = page.Next, mostHits
	}
}

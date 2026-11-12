package mail

import (
	"cmp"
	"slices"
	"time"

	"github.com/CappyT/go-jmap/mail"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// maxPreview is the longest preview an item carries, in characters.
const maxPreview = 256

// Address is one sender or recipient.
type Address struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// Item is one message in a search result. Every string in it except id and
// mailbox comes from a third party.
type Item struct {
	ID         string    `json:"id"`
	From       []Address `json:"from"`
	To         []Address `json:"to"`
	Subject    string    `json:"subject"`
	ReceivedAt string    `json:"received_at"`
	Mailbox    string    `json:"mailbox"`
	Unread     bool      `json:"unread"`
	Preview    string    `json:"preview"`
	Untrusted  bool      `json:"untrusted"`
}

func newItem(m mail.Email, boxes mailboxIndex) Item {
	preview, _ := tools.Cut(m.Preview, maxPreview)
	return Item{
		ID:         m.ID,
		From:       addresses(m.From),
		To:         addresses(m.To),
		Subject:    m.Subject,
		ReceivedAt: m.ReceivedAt.UTC().Format(time.RFC3339),
		Mailbox:    boxes.label(m.MailboxIDs),
		Unread:     !m.Keywords["$seen"],
		Preview:    preview,
		Untrusted:  true,
	}
}

func addresses(in []mail.Address) []Address {
	out := make([]Address, len(in))
	for i, a := range in {
		out[i] = Address{Name: a.Name, Email: a.Email}
	}
	return out
}

// mailboxIndex maps a mailbox id to its mailbox.
type mailboxIndex map[string]mail.Mailbox

func newMailboxIndex(list []mail.Mailbox) mailboxIndex {
	idx := make(mailboxIndex, len(list))
	for _, m := range list {
		idx[m.ID] = m
	}
	return idx
}

// trashID returns the id of the trash mailbox, or "" when there is none.
func (idx mailboxIndex) trashID() string {
	for id, m := range idx {
		if m.Role == "trash" {
			return id
		}
	}
	return ""
}

// label names the mailbox of a message: its role, or its name when the mailbox
// has no role. A message in several mailboxes gets inbox, else junk, else the
// first of the others by name.
func (idx mailboxIndex) label(ids map[string]bool) string {
	var inbox, junk bool
	var others []mail.Mailbox
	for id := range ids {
		m, ok := idx[id]
		if !ok {
			continue
		}
		switch m.Role {
		case "inbox":
			inbox = true
		case "junk":
			junk = true
		default:
			others = append(others, m)
		}
	}
	switch {
	case inbox:
		return "inbox"
	case junk:
		return "junk"
	case len(others) == 0:
		return ""
	}
	first := slices.MinFunc(others, func(a, b mail.Mailbox) int { return cmp.Compare(a.Name, b.Name) })
	return cmp.Or(first.Role, first.Name)
}

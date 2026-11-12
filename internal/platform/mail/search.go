package mail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/mail"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultSearchLimit = 10
	maxSearchLimit     = 25
)

type searchIn struct {
	Common
	Text      string `json:"text,omitempty" jsonschema:"words to find in the message"`
	From      string `json:"from,omitempty" jsonschema:"sender name or address"`
	To        string `json:"to,omitempty" jsonschema:"recipient address; matches the To and Cc headers exactly"`
	Subject   string `json:"subject,omitempty" jsonschema:"words in the subject"`
	After     string `json:"after,omitempty" jsonschema:"only mail received at or after this time, RFC 3339"`
	Before    string `json:"before,omitempty" jsonschema:"only mail received before this time, RFC 3339"`
	Unread    bool   `json:"unread,omitempty" jsonschema:"only unread mail; default false"`
	Limit     int    `json:"limit,omitempty" jsonschema:"messages per page, 1 to 25; default 10"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page"`
}

type searchOut struct {
	Items         []Item `json:"items"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

// searchToken is the page token of mail_search. It binds the anchor to the
// search that returned it.
type searchToken struct {
	Anchor      string `json:"a"`
	Fingerprint string `json:"f"`
}

// emailListProperties are the Email properties of a search item.
var emailListProperties = []string{"id", "mailboxIds", "keywords", "receivedAt", "from", "to", "cc", "subject", "preview"}

func (a *Adapter) searchTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "mail_search",
		Description: searchDescription,
		Toolset:     toolsetRead,
		Shape: func(t *mcp.Tool) {
			s := server.SchemaFor[searchIn]()
			s.Properties["limit"].Minimum = new(1.0)
			s.Properties["limit"].Maximum = new(float64(maxSearchLimit))
			t.InputSchema = s
		},
	}
	return addTool(a, spec, a.search)
}

// fingerprint identifies a search: the same filters on the same Account give
// the same value.
func (in searchIn) fingerprint(account string) string {
	b, err := json.Marshal([]any{account, in.Text, in.From, in.To, in.Subject, in.After, in.Before, in.Unread})
	if err != nil {
		panic("mail: search fingerprint: " + err.Error())
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func parseTime(name, s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, tools.Invalid(name + " must be an RFC 3339 time, such as 2026-11-12T10:00:00Z")
	}
	return &t, nil
}

func (a *Adapter) search(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	out := searchOut{Items: []Item{}}
	limit := in.Limit
	if limit == 0 {
		limit = defaultSearchLimit
	}
	if limit < 1 || limit > maxSearchLimit {
		return out, tools.Invalid("limit must be 1 to 25")
	}
	after, err := parseTime("after", in.After)
	if err != nil {
		return out, err
	}
	before, err := parseTime("before", in.Before)
	if err != nil {
		return out, err
	}
	in.To = strings.TrimSpace(in.To)
	if in.To != "" {
		if parsed, err := netmail.ParseAddress(in.To); err != nil || parsed.Name != "" || parsed.Address != in.To {
			return out, tools.Invalid("to must be one email address, such as agents+shop@example.test")
		}
	}
	fp := in.fingerprint(c.acct.name)
	var anchor string
	if in.PageToken != "" {
		var tok searchToken
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return out, err
		}
		if tok.Fingerprint != fp || tok.Anchor == "" {
			return out, tools.Invalid("page_token belongs to another search")
		}
		anchor = tok.Anchor
	}

	to := in.To
	queryLimit := limit
	if to != "" {
		queryLimit = 2 * limit
	}
	// A changed trash id needs a second query: the first one excluded the old id.
	var boxes mailboxIndex
	var ids []string
	var emails []mail.Email
	for range 2 {
		trash := c.acct.trash.id()
		filter := &mail.Filter{
			Text: in.Text, From: in.From, Subject: in.Subject,
			After: after, Before: before,
		}
		if to != "" {
			filter.AnyOf = []mail.Filter{{To: to}, {Cc: to}}
		}
		if trash != "" {
			filter.InMailboxOtherThan = []string{trash}
		}
		if in.Unread {
			filter.NotKeyword = "$seen"
		}
		args := mail.QueryArgs{
			Filter: filter,
			Sort:   []mail.Sort{{Property: "receivedAt"}},
			Anchor: anchor,
			Limit:  queryLimit,
		}
		if anchor != "" {
			args.AnchorOffset = 1
		}
		err = c.run(ctx, mail.Capability, func(ctx context.Context, t target, d stalwart.Doer) error {
			r := &jmap.Request{}
			mb := mail.AddMailboxGet(r, t.AccountID)
			q := mail.AddEmailQuery(r, t.AccountID, args)
			g := mail.AddEmailGet(r, t.AccountID, mail.GetArgs{IDsRef: mail.IDsOf(q), Properties: emailListProperties})
			resp, err := d.Do(ctx, r)
			if err != nil {
				return err
			}
			var boxList mail.MailboxGetResult
			var found mail.QueryResult
			var got mail.GetResult
			if err := resp.Decode(mb, &boxList); err != nil {
				return inMethod("Mailbox/get", err)
			}
			if err := resp.Decode(q, &found); err != nil {
				return inMethod("Email/query", err)
			}
			if err := resp.Decode(g, &got); err != nil {
				return inMethod("Email/get", err)
			}
			boxes, ids, emails = newMailboxIndex(boxList.List), found.IDs, got.List
			return nil
		})
		if err != nil {
			return out, err
		}
		now := boxes.trashID()
		c.acct.trash.set(now)
		if now == trash {
			break
		}
	}

	byID := make(map[string]mail.Email, len(emails))
	for _, e := range emails {
		byID[e.ID] = e
	}
	var page []mail.Email
	for _, id := range ids {
		if e, ok := byID[id]; ok && (to == "" || addressedTo(e, to)) {
			page = append(page, e)
		}
	}
	more := len(ids) >= queryLimit
	next := ""
	switch {
	case len(page) > limit:
		page, more = page[:limit], true
		next = page[limit-1].ID
	case len(page) == limit && more:
		next = page[limit-1].ID
	case more:
		next = ids[len(ids)-1]
	}
	for _, e := range page {
		out.Items = append(out.Items, newItem(e, boxes))
	}
	if more && next != "" {
		out.NextPageToken = tools.EncodePageToken(searchToken{Anchor: next, Fingerprint: fp})
	}
	return out, nil
}

// addressedTo reports whether the To or Cc header of e holds addr exactly,
// ignoring case.
func addressedTo(e mail.Email, addr string) bool {
	for _, list := range [][]mail.Address{e.To, e.Cc} {
		for _, a := range list {
			if strings.EqualFold(a.Email, addr) {
				return true
			}
		}
	}
	return false
}

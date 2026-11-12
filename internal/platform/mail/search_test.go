package mail

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

var t0 = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

func addr(email string) []jmaptest.Address { return []jmaptest.Address{{Email: email}} }

// mailAt adds a message received n minutes after t0 and returns its id.
func (f *fixture) mailAt(n int, m jmaptest.Message) string {
	m.ReceivedAt = t0.Add(time.Duration(n) * time.Minute)
	if m.Subject == "" {
		m.Subject = fmt.Sprintf("message %d", n)
	}
	return f.srv.AddMessage(m)
}

func ids(out searchOut) []string {
	var r []string
	for _, it := range out.Items {
		r = append(r, it.ID)
	}
	return r
}

func newSearchFixture(t *testing.T) *mcpFixture {
	t.Helper()
	return newMCPFixture(t, nil, "read")
}

func TestSearchMatchesAPlusAddressExactly(t *testing.T) {
	f := newSearchFixture(t)
	want := f.mailAt(1, jmaptest.Message{To: addr("agents+golangweekly@example.test"), Subject: "Go Weekly"})
	f.mailAt(2, jmaptest.Message{To: addr("agents+other@example.test")})
	f.mailAt(3, jmaptest.Message{To: addr("agents@example.test")})
	// The server matches this one by words, but it is another address.
	f.mailAt(4, jmaptest.Message{To: addr("agents.golangweekly@example.test")})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"to": "agents+golangweekly@example.test"})
	if got := ids(out); !slices.Equal(got, []string{want}) {
		t.Fatalf("ids = %v, want [%s]", got, want)
	}
	if it := out.Items[0]; !it.Untrusted || it.Subject != "Go Weekly" || it.Mailbox != "inbox" || !it.Unread || it.ReceivedAt != "2026-11-01T08:01:00Z" {
		t.Fatalf("item = %+v", it)
	}
	upper := callOK[searchOut](t, f, "mail_search", map[string]any{"to": "AGENTS+GolangWeekly@example.test"})
	if got := ids(upper); !slices.Equal(got, []string{want}) {
		t.Fatalf("case-insensitive ids = %v", got)
	}
}

func TestSearchFindsAPlusAddressInCc(t *testing.T) {
	f := newSearchFixture(t)
	want := f.mailAt(1, jmaptest.Message{To: addr("list@lists.example.net"), Cc: addr("agents+golangweekly@example.test")})
	f.mailAt(2, jmaptest.Message{To: addr("list@lists.example.net")})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"to": "agents+golangweekly@example.test"})
	if got := ids(out); !slices.Equal(got, []string{want}) {
		t.Fatalf("ids = %v, want [%s]", got, want)
	}
}

func TestSearchDoesNotFindMailDeliveredByEnvelopeOnly(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{To: addr("list@lists.example.net"), Subject: "golangweekly digest"})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"to": "agents+golangweekly@example.test"})
	if len(out.Items) != 0 || out.NextPageToken != "" {
		t.Fatalf("out = %+v", out)
	}
}

func TestSearchSkipsTheTrash(t *testing.T) {
	f := newSearchFixture(t)
	kept := f.mailAt(1, jmaptest.Message{})
	f.mailAt(2, jmaptest.Message{MailboxIDs: []string{jmaptest.TrashID}})
	both := f.mailAt(3, jmaptest.Message{MailboxIDs: []string{jmaptest.TrashID, jmaptest.InboxID}})
	out := callOK[searchOut](t, f, "mail_search", nil)
	if got := ids(out); !slices.Equal(got, []string{both, kept}) {
		t.Fatalf("ids = %v", got)
	}
}

func TestSearchFiltersUnread(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{Keywords: []string{"$seen"}})
	unread := f.mailAt(2, jmaptest.Message{})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"unread": true})
	if got := ids(out); !slices.Equal(got, []string{unread}) {
		t.Fatalf("ids = %v", got)
	}
	all := callOK[searchOut](t, f, "mail_search", map[string]any{"unread": false})
	if len(all.Items) != 2 || all.Items[1].Unread {
		t.Fatalf("all = %+v", all.Items)
	}
}

func TestSearchFiltersByTextSenderSubjectAndTime(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{From: addr("old@example.org"), Subject: "Old news"})
	hit := f.mailAt(10, jmaptest.Message{From: []jmaptest.Address{{Name: "Alice", Email: "alice@example.org"}}, Subject: "Weekly digest", Text: "pelican"})
	f.mailAt(20, jmaptest.Message{From: addr("bob@example.org"), Subject: "Other"})
	for name, args := range map[string]map[string]any{
		"text":    {"text": "pelican"},
		"from":    {"from": "alice"},
		"subject": {"subject": "digest"},
		"time":    {"after": t0.Add(5 * time.Minute).Format(time.RFC3339), "before": t0.Add(15 * time.Minute).Format(time.RFC3339)},
	} {
		out := callOK[searchOut](t, f, "mail_search", args)
		if got := ids(out); !slices.Equal(got, []string{hit}) {
			t.Errorf("%s: ids = %v, want [%s]", name, got, hit)
		}
	}
}

func TestSearchShowsTheJunkMailbox(t *testing.T) {
	f := newSearchFixture(t)
	id := f.mailAt(1, jmaptest.Message{MailboxIDs: []string{jmaptest.JunkID}, From: addr("noreply@example.com")})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"from": "noreply@example.com"})
	if len(out.Items) != 1 || out.Items[0].ID != id || out.Items[0].Mailbox != "junk" || !out.Items[0].Untrusted {
		t.Fatalf("out = %+v", out)
	}
}

func TestSearchNamesAMailboxWithoutARole(t *testing.T) {
	f := newSearchFixture(t)
	f.srv.AddMailbox(jmaptest.Mailbox{ID: "n", Name: "Newsletters"})
	f.mailAt(1, jmaptest.Message{MailboxIDs: []string{"n"}})
	f.mailAt(2, jmaptest.Message{MailboxIDs: []string{"n", jmaptest.JunkID}})
	f.mailAt(3, jmaptest.Message{MailboxIDs: []string{"n", jmaptest.JunkID, jmaptest.InboxID}})
	out := callOK[searchOut](t, f, "mail_search", nil)
	var got []string
	for _, it := range out.Items {
		got = append(got, it.Mailbox)
	}
	if !slices.Equal(got, []string{"inbox", "junk", "Newsletters"}) {
		t.Fatalf("mailboxes = %v", got)
	}
}

func TestSearchPagesStayStableWhenNewMailArrives(t *testing.T) {
	f := newSearchFixture(t)
	var all []string
	for i := 1; i <= 5; i++ {
		all = append(all, f.mailAt(i, jmaptest.Message{}))
	}
	slices.Reverse(all) // newest first
	first := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 2})
	if !slices.Equal(ids(first), all[:2]) || first.NextPageToken == "" {
		t.Fatalf("first = %+v", first)
	}
	f.mailAt(6, jmaptest.Message{})
	second := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 2, "page_token": first.NextPageToken})
	if !slices.Equal(ids(second), all[2:4]) || second.NextPageToken == "" {
		t.Fatalf("second = %v token %q, want %v", ids(second), second.NextPageToken, all[2:4])
	}
	last := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 2, "page_token": second.NextPageToken})
	if !slices.Equal(ids(last), all[4:]) || last.NextPageToken != "" {
		t.Fatalf("last = %+v", last)
	}
}

func TestSearchHasNoTokenOnAnExactlyFullLastPage(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{})
	f.mailAt(2, jmaptest.Message{})
	out := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 3})
	if len(out.Items) != 2 || out.NextPageToken != "" {
		t.Fatalf("out = %+v", out)
	}
	// A full page may have a next page: the token leads to an empty one.
	full := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 2})
	if len(full.Items) != 2 || full.NextPageToken == "" {
		t.Fatalf("full = %+v", full)
	}
	end := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 2, "page_token": full.NextPageToken})
	if len(end.Items) != 0 || end.NextPageToken != "" {
		t.Fatalf("end = %+v", end)
	}
}

func TestSearchRecipientFilterGivesAShortPageWithAToken(t *testing.T) {
	f := newSearchFixture(t)
	want := "agents+shop@example.test"
	// Six matches by words that are other addresses come between the two hits.
	var hits []string
	hits = append(hits, f.mailAt(1, jmaptest.Message{To: addr(want)}))
	for i := 2; i <= 7; i++ {
		f.mailAt(i, jmaptest.Message{To: addr("agents.shop@example.test")})
	}
	hits = append(hits, f.mailAt(8, jmaptest.Message{To: addr(want)}))
	slices.Reverse(hits)
	// limit 3 asks the query for 6 ids: the newest six, one of them a hit.
	first := callOK[searchOut](t, f, "mail_search", map[string]any{"to": want, "limit": 3})
	if len(first.Items) != 1 || first.Items[0].ID != hits[0] || first.NextPageToken == "" {
		t.Fatalf("first = %+v", first)
	}
	second := callOK[searchOut](t, f, "mail_search", map[string]any{"to": want, "limit": 3, "page_token": first.NextPageToken})
	if !slices.Equal(ids(second), hits[1:]) || second.NextPageToken != "" {
		t.Fatalf("second = %+v, want %v", second, hits[1:])
	}
}

func TestSearchRefusesAPageTokenOfAnotherSearch(t *testing.T) {
	f := newSearchFixture(t)
	for i := 1; i <= 3; i++ {
		f.mailAt(i, jmaptest.Message{})
	}
	first := callOK[searchOut](t, f, "mail_search", map[string]any{"limit": 1})
	text, failed := f.callTool(t, "mail_search", map[string]any{"limit": 1, "unread": true, "page_token": first.NextPageToken})
	if !failed || text != "invalid_argument: page_token belongs to another search" {
		t.Fatalf("got %v %q", failed, text)
	}
	text, failed = f.callTool(t, "mail_search", map[string]any{"page_token": "not a token"})
	if !failed || !strings.HasPrefix(text, "invalid_argument: ") {
		t.Fatalf("got %v %q", failed, text)
	}
}

func TestSearchRefusesAnExpiredPageToken(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{})
	in := searchIn{}
	token := tools.EncodePageToken(searchToken{Anchor: "gone", Fingerprint: in.fingerprint(testAccount)})
	text, failed := f.callTool(t, "mail_search", map[string]any{"page_token": token})
	if !failed || text != "invalid_argument: page token expired, start the search again" {
		t.Fatalf("got %v %q", failed, text)
	}
}

func TestSearchFollowsAChangedTrashID(t *testing.T) {
	f := newSearchFixture(t)
	kept := f.mailAt(1, jmaptest.Message{})
	f.mailAt(2, jmaptest.Message{MailboxIDs: []string{jmaptest.TrashID}})
	count := func(args map[string]any) (searchOut, int) {
		before := f.srv.APIRequests()
		out := callOK[searchOut](t, f, "mail_search", args)
		return out, f.srv.APIRequests() - before
	}
	out, n := count(nil)
	if !slices.Equal(ids(out), []string{kept}) || n != 2 {
		t.Fatalf("first search: ids %v in %d requests", ids(out), n)
	}
	out, n = count(nil)
	if !slices.Equal(ids(out), []string{kept}) || n != 1 {
		t.Fatalf("second search: ids %v in %d requests", ids(out), n)
	}
	f.srv.RotateTrashID()
	out, n = count(nil)
	if !slices.Equal(ids(out), []string{kept}) || n != 2 {
		t.Fatalf("search after the rotation: ids %v in %d requests", ids(out), n)
	}
}

func TestSearchRefusesBadArguments(t *testing.T) {
	f := newSearchFixture(t)
	for name, args := range map[string]map[string]any{
		"after":      {"after": "yesterday"},
		"before":     {"before": "2026-11-12"},
		"limit high": {"limit": 26},
		"limit low":  {"limit": -1},
	} {
		text, failed := f.callTool(t, "mail_search", args)
		if !failed {
			t.Errorf("%s: no error, text %q", name, text)
		}
	}
	text, failed := f.callTool(t, "mail_search", map[string]any{"after": "yesterday"})
	if !failed || !strings.HasPrefix(text, "invalid_argument: after must be an RFC 3339 time") {
		t.Errorf("after: %q", text)
	}
}

func TestSearchPageTokenIgnoresSpacesAroundTheRecipient(t *testing.T) {
	f := newSearchFixture(t)
	for i := 1; i <= 3; i++ {
		f.mailAt(i, jmaptest.Message{To: addr("agents+shop@example.test")})
	}
	first := callOK[searchOut](t, f, "mail_search", map[string]any{"to": "agents+shop@example.test", "limit": 2})
	second := callOK[searchOut](t, f, "mail_search", map[string]any{"to": " agents+shop@example.test ", "limit": 2, "page_token": first.NextPageToken})
	if len(second.Items) != 1 {
		t.Fatalf("second = %+v", second)
	}
}

func TestSearchRefusesARecipientThatIsNotAnAddress(t *testing.T) {
	f := newSearchFixture(t)
	f.mailAt(1, jmaptest.Message{To: addr("agents+shop@example.test")})
	for _, to := range []string{"shop", "Shop <agents+shop@example.test>", "a@b.c, d@e.f", "<agents+shop@example.test>"} {
		text, failed := f.callTool(t, "mail_search", map[string]any{"to": to})
		if !failed || !strings.HasPrefix(text, "invalid_argument: to must be one email address") {
			t.Errorf("to %q: got %v %q", to, failed, text)
		}
	}
	if f.srv.APIRequests() != 0 {
		t.Errorf("a bad recipient sent %d requests", f.srv.APIRequests())
	}
}

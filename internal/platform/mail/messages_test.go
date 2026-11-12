package mail

import (
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/reach-mcp/internal/config"
)

func newMessagesFixture(t *testing.T, bodyCut int) *mcpFixture {
	t.Helper()
	l := testLimits()
	l.BodyCut = bodyCut
	return newMCPFixture(t, &l, "read")
}

func getMessages(t *testing.T, f *mcpFixture, offset int, ids ...string) messagesOut {
	t.Helper()
	args := map[string]any{"ids": ids}
	if offset > 0 {
		args["offset"] = offset
	}
	return callOK[messagesOut](t, f, "mail_get_messages", args)
}

const newsletter = `<!doctype html><html><head><title>Hidden title</title><style>p{color:red}</style></head>
<body><script>var secret = "hidden script";</script><!-- hidden comment -->
<h1>Welcome</h1><p>Please <a href="https://example.com/confirm?t=1">confirm</a> your signup.</p></body></html>`

func TestGetMessagesConvertsAnHTMLOnlyNewsletter(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{
		From: []jmaptest.Address{{Name: "News", Email: "news@example.com"}}, To: addr("agents+news@example.test"),
		Subject: "Confirm", HTML: newsletter, ListUnsubscribe: []string{"https://example.com/unsub"},
		Cc: addr("cc@example.com"), ReplyTo: addr("reply@example.com"),
	})
	out := getMessages(t, f, 0, id)
	if len(out.Messages) != 1 {
		t.Fatalf("out = %+v", out)
	}
	m := out.Messages[0]
	if m.Text != "Welcome\n\nPlease confirm [https://example.com/confirm?t=1] your signup." {
		t.Errorf("text = %q", m.Text)
	}
	for _, bad := range []string{"<", ">", "hidden", "Hidden", "color"} {
		if strings.Contains(m.Text, bad) {
			t.Errorf("text holds %q: %q", bad, m.Text)
		}
	}
	if !slices.Equal(m.Links, []string{"https://example.com/confirm?t=1"}) || m.TextTruncated || m.NextOffset != 0 {
		t.Errorf("links %v, truncated %v, next %d", m.Links, m.TextTruncated, m.NextOffset)
	}
	if !m.Untrusted || m.ID != id || m.Subject != "Confirm" || m.Mailbox != "inbox" || !m.Unread ||
		m.From[0].Name != "News" || m.To[0].Email != "agents+news@example.test" ||
		m.Cc[0].Email != "cc@example.com" || m.ReplyTo[0].Email != "reply@example.com" ||
		!slices.Equal(m.ListUnsubscribe, []string{"https://example.com/unsub"}) {
		t.Errorf("message = %+v", m)
	}
}

func TestGetMessagesPrefersTheTextPart(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{
		Text: "Plain body.\r\nSecond line, see https://example.com/plain.",
		HTML: `<p>HTML body <a href="https://example.com/html">link</a></p>`,
	})
	m := getMessages(t, f, 0, id).Messages[0]
	if m.Text != "Plain body.\nSecond line, see https://example.com/plain." {
		t.Errorf("text = %q", m.Text)
	}
	if !slices.Equal(m.Links, []string{"https://example.com/html"}) {
		t.Errorf("links = %v", m.Links)
	}
}

func TestGetMessagesTakesLinksFromPlainTextWithoutHTML(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{Text: "Confirm: https://example.com/c?t=1, or https://example.com/c?t=1."})
	m := getMessages(t, f, 0, id).Messages[0]
	if !slices.Equal(m.Links, []string{"https://example.com/c?t=1"}) {
		t.Errorf("links = %v", m.Links)
	}
}

func TestGetMessagesReadsALongMessageByOffset(t *testing.T) {
	f := newMessagesFixture(t, 100)
	body := strings.Repeat("0123456789é", 23) // 253 characters, 276 bytes
	id := f.mailAt(1, jmaptest.Message{Text: body})
	first := getMessages(t, f, 0, id).Messages[0]
	if first.Text != string([]rune(body)[:100]) || !first.TextTruncated || first.NextOffset != 100 {
		t.Fatalf("first: %d chars, truncated %v, next %d", len([]rune(first.Text)), first.TextTruncated, first.NextOffset)
	}
	second := getMessages(t, f, first.NextOffset, id).Messages[0]
	if second.Text != string([]rune(body)[100:200]) || !second.TextTruncated || second.NextOffset != 200 {
		t.Fatalf("second: %d chars, truncated %v, next %d", len([]rune(second.Text)), second.TextTruncated, second.NextOffset)
	}
	last := getMessages(t, f, second.NextOffset, id).Messages[0]
	if last.Text != string([]rune(body)[200:]) || last.TextTruncated || last.NextOffset != 0 {
		t.Fatalf("last: %d chars, truncated %v, next %d", len([]rune(last.Text)), last.TextTruncated, last.NextOffset)
	}
}

func TestGetMessagesListsALinkPastTheCut(t *testing.T) {
	f := newMessagesFixture(t, 100)
	doc := "<p>" + strings.Repeat("word ", 100) + `</p><p><a href="https://example.com/confirm?t=1">Confirm</a></p>`
	id := f.mailAt(1, jmaptest.Message{HTML: doc})
	m := getMessages(t, f, 0, id).Messages[0]
	if !m.TextTruncated || strings.Contains(m.Text, "confirm") {
		t.Fatalf("text is not cut before the link: %q", m.Text)
	}
	if !slices.Equal(m.Links, []string{"https://example.com/confirm?t=1"}) {
		t.Fatalf("links = %v", m.Links)
	}
}

func TestGetMessagesMarksABodyValueThatStalwartCut(t *testing.T) {
	f := newMessagesFixture(t, 4000)
	id := f.mailAt(1, jmaptest.Message{Text: strings.Repeat("a", maxBodyValueBytes+500)})
	local := maxBodyValueBytes
	near := getMessages(t, f, local-10, id).Messages[0]
	if near.Text != strings.Repeat("a", 10) || !near.TextTruncated || near.NextOffset != 0 {
		t.Fatalf("near the end: %d chars, truncated %v, next %d", len(near.Text), near.TextTruncated, near.NextOffset)
	}
	start := getMessages(t, f, 0, id).Messages[0]
	if len(start.Text) != 4000 || !start.TextTruncated || start.NextOffset != 4000 {
		t.Fatalf("start: %d chars, truncated %v, next %d", len(start.Text), start.TextTruncated, start.NextOffset)
	}
}

func TestGetMessagesMarksACutHTMLPartBesideAWholeText(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	doc := "<p>" + strings.Repeat("a", maxBodyValueBytes) + `</p><p><a href="https://example.com/lost">Lost</a></p>`
	id := f.mailAt(1, jmaptest.Message{Text: "short", HTML: doc})
	m := getMessages(t, f, 0, id).Messages[0]
	if m.Text != "short" || !m.TextTruncated || m.NextOffset != 0 || slices.Contains(m.Links, "https://example.com/lost") {
		t.Fatalf("text %q, truncated %v, next %d, links %v", m.Text, m.TextTruncated, m.NextOffset, m.Links)
	}
}

func TestGetMessagesOffsetPastTheEndGivesEmptyText(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{Text: "short"})
	m := getMessages(t, f, 99, id).Messages[0]
	if m.Text != "" || m.TextTruncated || m.NextOffset != 0 {
		t.Fatalf("message = %+v", m)
	}
}

func TestGetMessagesFailsOnAnUnknownIDAmongKnownIDs(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	known := f.mailAt(1, jmaptest.Message{Text: "x"})
	text, failed := f.callTool(t, "mail_get_messages", map[string]any{"ids": []string{known, "nope", "nada"}})
	if !failed || text != "not_found: message nope, nada" {
		t.Fatalf("got %v %q", failed, text)
	}
}

func TestGetMessagesKeepsTheOrderOfTheIDs(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	a := f.mailAt(1, jmaptest.Message{Text: "a"})
	b := f.mailAt(2, jmaptest.Message{Text: "b"})
	out := getMessages(t, f, 0, b, a)
	if len(out.Messages) != 2 || out.Messages[0].ID != b || out.Messages[1].ID != a {
		t.Fatalf("out = %+v", out)
	}
}

func TestGetMessagesRefusesBadArguments(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{Text: "x"})
	var eleven []string
	for range 11 {
		eleven = append(eleven, id)
	}
	for name, args := range map[string]map[string]any{
		"no ids":     {"ids": []string{}},
		"eleven ids": {"ids": eleven},
		"offset":     {"ids": []string{id}, "offset": -1},
	} {
		if text, failed := f.callTool(t, "mail_get_messages", args); !failed {
			t.Errorf("%s: no error, text %q", name, text)
		}
	}
}

func TestGetMessagesDoesNotLogMessageText(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	id := f.mailAt(1, jmaptest.Message{Subject: "private subject", Text: "private body"})
	f.srv.FailNext(500, "")
	f.callTool(t, "mail_get_messages", map[string]any{"ids": []string{id}})
	getMessages(t, f, 0, id)
	if logs := f.logs.String(); strings.Contains(logs, "private") || strings.Contains(logs, jmaptest.DefaultToken) {
		t.Fatalf("the log holds message text or the API key:\n%s", logs)
	}
}

func TestGetMessagesAsksForOneIDWhenTheAnswerIsTooLarge(t *testing.T) {
	f := newMessagesFixture(t, config.DefaultLimits.BodyCut)
	// A control character takes 6 bytes in JSON, so 5 messages exceed 8 MiB.
	big := strings.Repeat("\x01", maxBodyValueBytes)
	var ids []string
	for i := range 5 {
		ids = append(ids, f.mailAt(i+1, jmaptest.Message{Text: big, HTML: big}))
	}
	text, failed := f.callTool(t, "mail_get_messages", map[string]any{"ids": ids})
	want := "invalid_argument: the messages are too large to read together, read them one id at a time"
	if !failed || text != want {
		t.Fatalf("got %v %q", failed, text)
	}
	one := getMessages(t, f, 0, ids[0])
	if len(one.Messages) != 1 {
		t.Fatalf("one id: %+v", one)
	}
}

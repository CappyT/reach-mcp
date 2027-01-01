package instagram

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func writeHarness(t *testing.T) (*harness, *servertest.Session) {
	t.Helper()
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json"))
	h.fake.on(pThread, fixture(t, "thread.json"))
	h.fake.on("users/alice.fake/usernameinfo/", aliceProfile)
	h.fake.on("users/77/info/", aliceProfile)
	h.fake.on(pByID, fixture(t, "profile.json"))
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
}

var aliceProfile = reply{status: 200, body: `{"status":"ok","user":{"pk":77,"pk_id":"77","username":"alice.fake","full_name":"Alice Fake"}}`}

// inbox returns an inbox page that holds the thread of testdata/thread.json.
func inbox(t *testing.T, edits ...string) reply {
	t.Helper()
	r := fixture(t, "thread.json", edits...)
	thread := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(r.body, `{"status": "ok", "thread": `)), "}")
	r.body = `{"status":"ok","inbox":{"has_older":true,"oldest_cursor":"page-2","threads":[` + thread + `]}}`
	return r
}

func TestListConversations(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pDirect, inbox(t))
	h.fake.on(pRequests, inbox(t, `"pending": false`, `"pending": true`))
	var out conversationsOut
	s.Read(t, conversationsTool, nil, &out)
	if len(out.Conversations) != 1 || !out.Untrusted || out.NextPageToken == "" {
		t.Fatalf("result = %+v", out)
	}
	c := out.Conversations[0]
	if c.ID != "5001" || c.Title != "" || len(c.Participants) != 1 || c.Participants[0].Username != "alice.fake" || c.Request || !c.Unread {
		t.Errorf("chat = %+v", c)
	}
	if m := c.LastMessage; m == nil || m.Text != "Fake long message" || m.Sender != "alice.fake" || m.Own || m.SentAt != "2026-09-21T14:16:40Z" {
		t.Errorf("last message = %+v", m)
	}
	s.Read(t, conversationsTool, map[string]any{"page_token": out.NextPageToken}, new(conversationsOut))
	if got := h.lastSent().Get("cursor"); got != "page-2" {
		t.Errorf("cursor = %q", got)
	}
	s.Refused(t, conversationsTool, map[string]any{"folder": folderRequests, "page_token": out.NextPageToken}, tools.CodeInvalidArgument)
	s.Read(t, conversationsTool, map[string]any{"folder": folderRequests}, &out)
	if !out.Conversations[0].Request {
		t.Errorf("a pending chat is no request: %+v", out.Conversations[0])
	}
}

func TestGetMessages(t *testing.T) {
	h, s := writeHarness(t)
	h.a.limits.BodyCut = 9
	var out messagesOut
	s.Read(t, messagesTool, map[string]any{"conversation_id": "5001"}, &out)
	if len(out.Messages) != 2 || !out.Untrusted {
		t.Fatalf("result = %+v", out)
	}
	if m := out.Messages[0]; m.Text != "Fake long" || !m.TextTruncated || m.Own {
		t.Errorf("text message = %+v", m)
	}
	m := out.Messages[1]
	if !m.Own || m.Kind != "link" || m.Text != "see https" || len(m.Attachments) != 1 ||
		m.Attachments[0] != (Attachment{Title: "Fake page", Text: "About fakes", URL: "https://example.com/a"}) {
		t.Errorf("link message = %+v", m)
	}
	s.Read(t, messagesTool, map[string]any{"conversation_id": "5001", "page_token": out.NextPageToken}, new(messagesOut))
	if got := h.lastSent().Get("cursor"); got != "older-1" {
		t.Errorf("cursor = %q", got)
	}
	s.Refused(t, messagesTool, map[string]any{"conversation_id": "alice"}, tools.CodeInvalidArgument)
}

func TestSendMessage(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pSend, reply{status: 200, body: `{"status":"ok","payload":{"item_id":"m9","thread_id":"5001"}}`})
	for name, tc := range map[string]struct {
		args         map[string]any
		field, value string
	}{
		"chat": {map[string]any{"conversation_id": "5001", "text": "hi there"}, "thread_ids", "[5001]"},
		"user": {map[string]any{"to": "alice.fake", "text": "hi there"}, "recipient_users", "[[77]]"},
	} {
		t.Run(name, func(t *testing.T) {
			var out Sent
			asked := s.Write(t, "instagram_send_message", tc.args, &out)
			if asked != "instagram/brand: message to @alice.fake (\"Alice Fake\")\n\nhi there" {
				t.Errorf("the Owner saw %q", asked)
			}
			if form := h.lastSent(); form.Get(tc.field) != tc.value || form.Get("text") != "hi there" {
				t.Errorf("sent %v", form)
			}
			if out != (Sent{ConversationID: "5001", MessageID: "m9"}) {
				t.Errorf("result = %+v", out)
			}
		})
	}
}

func TestSendMessageRefuses(t *testing.T) {
	h, s := writeHarness(t)
	for name, args := range map[string]map[string]any{
		"no receiver":   {"text": "x"},
		"two receivers": {"to": "alice.fake", "conversation_id": "5001", "text": "x"},
		"blank text":    {"to": "alice.fake", "text": " "},
	} {
		t.Run(name, func(t *testing.T) { s.Refused(t, "instagram_send_message", args, tools.CodeInvalidArgument) })
	}
	args := map[string]any{"conversation_id": "5001", "text": "x"}
	h.fake.on(pSend, reply{status: 200, body: `{"status":"ok","payload":{"error_code":"1","client_facing_error_message":"This person takes no messages"}}`})
	if text := s.Failed(t, "instagram_send_message", args, tools.CodeUpstream); !strings.Contains(text, "takes no messages") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(pSend, reply{status: 502, body: `<html>`})
	if text := s.Failed(t, "instagram_send_message", args, tools.CodeUpstream); !strings.Contains(text, "may have happened") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(pThread, fixture(t, "thread.json", `"pending": false`, `"pending": true`))
	s.Refused(t, "instagram_send_message", args, tools.CodeUnavailable)
}

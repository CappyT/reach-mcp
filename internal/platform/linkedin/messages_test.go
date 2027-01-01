package linkedin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	aliceID      = "ACoAAFAKE000000000000000000000000000101"
	conversation = "urn:li:msg_conversation:(urn:li:fsd_profile:" + ownID + ",5020-FAKE019)"
	noThreads    = `{"data":{"messengerConversationsByCategory":{"elements":[]}}}`
)

func writeHarness(t *testing.T) (*harness, *servertest.Session) {
	t.Helper()
	h := newHarness(t)
	h.imported(t)
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
}

// sentBody decodes the body of the newest request.
func (h *harness) sentBody(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(h.lastSent().body), &out); err != nil {
		t.Fatalf("body %q: %v", h.lastSent().body, err)
	}
	return out
}

func ok(body string) reply { return reply{status: 200, body: body} }

func chat(messages ...string) reply {
	return ok(`{"data":{"messengerMessagesByAnchorTimestamp":{"metadata":{"prevCursor":"older=="},"elements":[` + strings.Join(messages, ",") + `]}}}`)
}

func chatMessage(id, sender, name, text string) string {
	return fmt.Sprintf(`{"entityUrn":"urn:li:msg_message:(urn:li:fsd_profile:%[1]s,%[2]s)","deliveredAt":1790000000000,"body":{"text":%[5]q},
		"sender":{"hostIdentityUrn":"urn:li:fsd_profile:%[3]s","backendUrn":"urn:li:member:1","participantType":{"member":{"firstName":{"text":%[4]q},"lastName":{"text":"Fake"},"profileUrl":"https://www.linkedin.com/in/%[4]s"}}}}`,
		ownID, id, sender, name, text)
}

func TestListConversations(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qInbox, fixture(t, "conversations.json"))
	var out conversationsOut
	s.Read(t, conversationsTool, nil, &out)
	if len(out.Conversations) != 2 || !out.Untrusted || out.NextPageToken == "" {
		t.Fatalf("result = %+v", out)
	}
	c := out.Conversations[0]
	if c.ID != conversation || c.Unread != 1 || c.Request || len(c.Participants) != 1 || c.Participants[0].Name != "Fake firstName 3 Fake lastName 4" {
		t.Errorf("conversation = %+v", c)
	}
	if m := c.LastMessage; m == nil || m.Text != "Fake body 22" || m.Own || m.Sender != c.Participants[0].Name || m.SentAt != "2026-09-21T14:13:20Z" {
		t.Errorf("last message = %+v", m)
	}
	s.Read(t, conversationsTool, map[string]any{"page_token": out.NextPageToken}, new(conversationsOut))
	if got := h.lastSent().variables; !strings.Contains(got, "nextCursor:FAKEnextCursor") {
		t.Errorf("variables = %s", got)
	}
	s.Refused(t, conversationsTool, map[string]any{"folder": folderSpam, "page_token": out.NextPageToken}, tools.CodeInvalidArgument)
	s.Read(t, conversationsTool, map[string]any{"folder": folderRequests}, new(conversationsOut))
	if got := h.lastSent().variables; !strings.Contains(got, "category:MESSAGE_REQUEST_PENDING") {
		t.Errorf("variables = %s", got)
	}
}

func TestGetMessages(t *testing.T) {
	h, s := writeHarness(t)
	h.a.limits.BodyCut = 5
	h.fake.on(qMessages, chat(chatMessage("1", ownID, "Me", "hello"), chatMessage("2", aliceID, "Alice", "long text")))
	h.fake.on(qOlderMessages, fixture(t, "older_messages.json"))
	var out messagesOut
	args := map[string]any{"conversation_id": conversation}
	s.Read(t, messagesTool, args, &out)
	if len(out.Messages) != 2 || !out.Untrusted || out.Messages[0].Text != "long " || !out.Messages[0].TextTruncated || out.Messages[0].Own ||
		out.Messages[0].Sender != "Alice Fake" || out.Messages[1].Text != "hello" || !out.Messages[1].Own {
		t.Fatalf("result = %+v, want the newest message first", out)
	}
	var last messagesOut
	s.Read(t, messagesTool, map[string]any{"conversation_id": conversation, "page_token": out.NextPageToken}, &last)
	if len(last.Messages) != 1 || last.NextPageToken != "" || !strings.Contains(h.lastSent().variables, "prevCursor:older") {
		t.Errorf("last page = %+v after %s", last, h.lastSent().variables)
	}
	for _, id := range []string{"5020", strings.ReplaceAll(conversation, ownID, aliceID)} {
		s.Refused(t, messagesTool, map[string]any{"conversation_id": id}, tools.CodeInvalidArgument)
	}
}

func TestSendMessageInAConversation(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qInbox, fixture(t, "conversations.json"))
	h.fake.on(aSend, ok(`{"value":{"entityUrn":"urn:li:msg_message:new","conversationUrn":"`+conversation+`"}}`))
	args := map[string]any{"conversation_id": conversation, "text": "hi there"}
	var out Sent
	if asked := s.Write(t, "linkedin_send_message", args, &out); asked != "linkedin/main: message to \"Fake firstName 3 Fake lastName 4\" (https://www.linkedin.com/fake/2)\n\nhi there" {
		t.Errorf("the Owner saw %q", asked)
	}
	message := h.sentBody(t)["message"].(map[string]any)
	if message["conversationUrn"] != conversation || message["body"].(map[string]any)["text"] != "hi there" || out != (Sent{ConversationID: conversation, MessageID: "urn:li:msg_message:new"}) {
		t.Errorf("sent %v, result %+v", message, out)
	}

	h.fake.on(aSend, serverError)
	if text := s.Failed(t, "linkedin_send_message", args, tools.CodeUpstream); !strings.Contains(text, "may have happened") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(qInbox, fixture(t, "conversations.json", `"PRIMARY_INBOX"`, `"MESSAGE_REQUEST_PENDING"`))
	s.Refused(t, "linkedin_send_message", args, tools.CodeUnavailable)
}

func TestSendMessageNamesTheSendersOfAnOldConversation(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qInbox, ok(noThreads))
	h.fake.on(qMessages, chat(chatMessage("1", ownID, "Me", "hello"), chatMessage("2", aliceID, "Alice", "x"), chatMessage("3", aliceID, "Alice", "y")))
	h.fake.on(aSend, ok(`{"value":{}}`))
	args := map[string]any{"conversation_id": conversation, "text": "hi"}
	if asked := s.Write(t, "linkedin_send_message", args, new(Sent)); asked != "linkedin/main: message to the conversation with \"Alice Fake\" (https://www.linkedin.com/in/Alice)\n\nhi" {
		t.Errorf("the Owner saw %q", asked)
	}
	h.fake.on(qMessages, chat(chatMessage("1", ownID, "Me", "hello")))
	s.Refused(t, "linkedin_send_message", args, tools.CodeUnavailable)
}

func TestSendMessageToAMember(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(qProfile, fixture(t, "profile.json", ownID, aliceID))
	h.fake.on(aSend, ok(`{"value":{}}`))
	args := map[string]any{"to": aliceID, "text": "hi"}

	h.fake.on(qRecipients, ok(`{"data":{"messengerConversationsByRecipients":{"elements":[]}}}`))
	asked := s.Write(t, "linkedin_send_message", args, new(Sent))
	if !strings.HasPrefix(asked, "linkedin/main: message to \"Fake") || !strings.HasSuffix(asked, "\n\nhi") {
		t.Errorf("the Owner saw %q", asked)
	}
	if got := fmt.Sprint(h.sentBody(t)["hostRecipientUrns"]); got != "[urn:li:fsd_profile:"+aliceID+"]" {
		t.Errorf("recipients = %s", got)
	}

	h.fake.on(qRecipients, ok(`{"data":{"messengerConversationsByRecipients":{"elements":[{"entityUrn":"`+conversation+`"}]}}}`))
	s.Write(t, "linkedin_send_message", args, new(Sent))
	if body := h.sentBody(t); body["hostRecipientUrns"] != nil || body["message"].(map[string]any)["conversationUrn"] != conversation {
		t.Errorf("sent %v, want the conversation that exists", body)
	}

	h.fake.on(qProfile, fixture(t, "profile.json"))
	for name, args := range map[string]map[string]any{
		"no receiver":        {"text": "x"},
		"two receivers":      {"to": aliceID, "conversation_id": conversation, "text": "x"},
		"blank text":         {"to": aliceID, "text": " "},
		"the Account itself": {"to": ownID, "text": "x"},
	} {
		t.Run(name, func(t *testing.T) { s.Refused(t, "linkedin_send_message", args, tools.CodeInvalidArgument) })
	}
}

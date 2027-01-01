package twitter

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const sentBody = `{"entries":[{"message":{"id":"50","time":"1790000000000","conversation_id":"1-2","message_data":{"id":"50","sender_id":"1","text":"hi"}}}]}`

// inboxPage holds a readable chat with Bob, an encrypted one with Carl and a
// group of both.
func inboxPage(more bool) reply {
	return twittertest.Data("get_initial_chat_page", twittertest.Inbox(more,
		twittertest.Chat("1:2", twittertest.Message("41", "2", "Hello from Bob"), ada, bob),
		twittertest.Chat("1:3", twittertest.EncryptedMessage("40", "3"), ada, carl),
		twittertest.Chat("g9", twittertest.Message("39", "1", "Hello team"), ada, bob, carl)))
}

func TestListConversations(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pInbox, inboxPage(true))
	var out conversationsOut
	h.result(t, conversationsTool, nil, &out)
	if len(out.Conversations) != 3 || !out.Untrusted || out.NextPageToken == "" {
		t.Fatalf("result = %+v", out)
	}
	plain, encrypted, group := out.Conversations[0], out.Conversations[1], out.Conversations[2]
	if plain.ID != "1:2" || plain.Group || plain.Encrypted || !plain.Unread || len(plain.Participants) != 1 || plain.Participants[0].Handle != "bob" ||
		plain.LastMessage == nil || plain.LastMessage.Text != "Hello from Bob" || plain.LastMessage.Own || plain.LastMessage.SentAt != "2026-09-21T14:13:20Z" {
		t.Errorf("chat = %+v, last message %+v", plain, plain.LastMessage)
	}
	if !encrypted.Encrypted || encrypted.LastMessage == nil || !encrypted.LastMessage.Encrypted || encrypted.LastMessage.Text != "" {
		t.Errorf("encrypted chat = %+v, last message %+v", encrypted, encrypted.LastMessage)
	}
	if !group.Group || group.Title != "Team" || group.Unread || !group.LastMessage.Own || len(group.Participants) != 2 {
		t.Errorf("group = %+v", group)
	}

	h.fake.On(pInboxLater, twittertest.Data("get_inbox_page", twittertest.Inbox(false, twittertest.Chat("1:4", "", ada))))
	var later conversationsOut
	h.result(t, conversationsTool, map[string]any{"page_token": out.NextPageToken}, &later)
	if len(later.Conversations) != 1 || later.NextPageToken != "" || later.Conversations[0].LastMessage != nil {
		t.Errorf("page 2 = %+v", later)
	}
}

func TestGetMessages(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pMessages, twittertest.Data("get_conversation_page", m{"has_more": true, "encoded_message_events": []string{
		twittertest.Message("11", "2", "Hello"), twittertest.Message("12", "1", "Hi Bob"), twittertest.EncryptedMessage("13", "2"),
	}}))
	args := map[string]any{"conversation_id": "1:2"}
	var out messagesOut
	h.result(t, messagesTool, args, &out)
	if len(out.Messages) != 3 || !out.Untrusted || out.NextPageToken == "" {
		t.Fatalf("result = %+v", out)
	}
	if msg := out.Messages[0]; msg.ID != "13" || !msg.Encrypted || msg.Text != "" {
		t.Errorf("encrypted message = %+v", msg)
	}
	if msg := out.Messages[1]; !msg.Own || msg.Text != "Hi Bob" || msg.Encrypted {
		t.Errorf("own message = %+v", msg)
	}
	if msg := out.Messages[2]; msg.Own || msg.SenderID != "2" {
		t.Errorf("message of Bob = %+v", msg)
	}
	args["page_token"] = out.NextPageToken
	h.result(t, messagesTool, args, &out)
	if got := h.last().Variables["min_local_sequence_id"]; got != "11" {
		t.Errorf("cursor = %v", got)
	}
	h.refusedUnsent(t, messagesTool, map[string]any{"conversation_id": "1:3", "page_token": out.NextPageToken})
	h.fake.On(pMessages, twittertest.Data("get_conversation_page", nil))
	h.toolError(t, messagesTool, map[string]any{"conversation_id": "1:2"}, "not_found: ")
}

func TestSendMessage(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pInbox, inboxPage(false))
	h.fake.On(pSend, reply{Body: sentBody})
	for name, tc := range map[string]struct {
		args   map[string]any
		target string
		chat   string
	}{
		"chat":  {map[string]any{"conversation_id": "1:2"}, "x/brand: message to @bob (\"Bob\")\n\nhi", "1-2"},
		"user":  {map[string]any{"to": "@bob"}, "x/brand: message to @bob (\"Bob\")\n\nhi", "2-1"},
		"group": {map[string]any{"conversation_id": "g9"}, `message to the group "Team" (g9). X names only some members of a group. Here it names: @bob ("Bob"), @carl`, "9"},
	} {
		tc.args["text"] = "hi"
		var out Sent
		wantText(t, s.Write(t, "x_send_message", tc.args, &out), tc.target)
		if v := h.last().Variables; v["conversation_id"] != tc.chat || v["text"] != "hi" || out.MessageID != "50" {
			t.Errorf("%s: sent %v, result %+v", name, v, out)
		}
	}
}

func TestSendMessageRefusals(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pInbox, inboxPage(true))
	unreadable := twittertest.Chat("1:4", "", ada)
	delete(unreadable, "latest_message_events")
	h.fake.On(pInboxLater, twittertest.Data("get_inbox_page", twittertest.Inbox(true, unreadable)))
	for name, tc := range map[string]struct {
		args       map[string]any
		code, text string
	}{
		"empty text":     {map[string]any{"to": "bob", "text": " "}, tools.CodeInvalidArgument, "text is empty"},
		"no target":      {map[string]any{"text": "hi"}, tools.CodeInvalidArgument, "either"},
		"two targets":    {map[string]any{"text": "hi", "to": "bob", "conversation_id": "1:2"}, tools.CodeInvalidArgument, "either"},
		"bad chat":       {map[string]any{"text": "hi", "conversation_id": "1-2"}, tools.CodeInvalidArgument, conversationsTool},
		"encrypted chat": {map[string]any{"text": "hi", "conversation_id": "1:3"}, tools.CodeUnavailable, "only encrypted messages"},
		"unknown layout": {map[string]any{"text": "hi", "conversation_id": "1:4"}, tools.CodeInternal, outdatedMsg},
		"old chat":       {map[string]any{"text": "hi", "conversation_id": "1:8"}, tools.CodeNotFound, "For a chat of two, name the member with to; a group needs a new message in the X app first"},
	} {
		if text := s.Refused(t, "x_send_message", tc.args, tc.code); !strings.Contains(text, tc.text) {
			t.Errorf("%s: error = %q", name, text)
		}
		h.clock.Advance(tokenRefill)
	}
	h.fake.On(pProfile, profile(ada))
	s.Refused(t, "x_send_message", map[string]any{"text": "hi", "to": "ada"}, tools.CodeInvalidArgument)
}

// X tells only after the call that a chat without a readable last message moved
// to XChat.
func TestSendMessageToAnEncryptedChat(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pSend, twittertest.Failure(403, 485, "upgraded"))
	if text := s.Failed(t, "x_send_message", map[string]any{"text": "hi", "to": "bob"}, tools.CodeUnavailable); !strings.Contains(text, "the Owner answers it on x.com") {
		t.Errorf("error = %q", text)
	}
}

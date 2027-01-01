package telegram

import (
	"context"
	"slices"
	"strings"
	"testing"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/CappyT/go-telegram/telegramtest"

	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

const imageURL = "https://example.com/1.jpg"

func wantText(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("the Owner saw\n%s\nwant\n%s", got, want)
	}
}

// fakeImage answers every picture download.
func fakeImage(_ context.Context, u string) (*webimage.Image, error) {
	if u != imageURL {
		return nil, tools.Invalid("no such image")
	}
	return &webimage.Image{JPEG: []byte("fake picture"), Width: 40, Height: 50}, nil
}

func count(calls []string, method string) int {
	n := 0
	for _, c := range calls {
		if c == method {
			n++
		}
	}
	return n
}

func TestSendMessage(t *testing.T) {
	h, s := toolHarness(t, toolsetDM)
	h.a.fetchImage = fakeImage
	long := strings.Repeat("0123456789", 400)
	for name, tc := range map[string]struct {
		args   map[string]any
		asked  string
		method string
		// topic is the topic of the new message.
		topic int
	}{
		"to a user": {
			map[string]any{"chat": "@ada_example", "text": long},
			"user \"Ada Example\", @ada_example\n\n" + long, "messages.sendMessage", 0,
		},
		"silent to a group": {
			map[string]any{"chat": group, "text": "Hello", "silent": true},
			"group \"Book club\", id -2001, 2 members\nwithout a sound for the receivers\n\nHello", "messages.sendMessage", 0,
		},
		"reply": {
			map[string]any{"chat": friend, "text": "Yes", "reply_to": 102},
			"user \"Ada Example\", @ada_example\nin reply to the message 102 of user \"Ada Example\", @ada_example\n> Good, see you at the station\n\nYes", "messages.sendMessage", 0,
		},
		"topic": {
			map[string]any{"chat": forum, "text": "Hi", "topic": 10},
			"supergroup \"Example Forum\", id -1000000003003, 2 members\nin the topic \"Help\"\n\nHi", "messages.sendMessage", 10,
		},
		"reply in a topic": {
			map[string]any{"chat": forum, "text": "Hi", "reply_to": 11},
			"supergroup \"Example Forum\", id -1000000003003, 2 members\nin reply to the message 11 of user \"Ada Example\", @ada_example\n> How do I start?\nin the topic \"Help\"\n\nHi", "messages.sendMessage", 10,
		},
		"picture": {
			map[string]any{"chat": friend, "image_url": imageURL, "text": "Look"},
			"user \"Ada Example\", @ada_example\nPicture: \"" + imageURL + "\" (40x50)\n\nLook", "messages.sendMedia", 0,
		},
		"picture without a text": {
			map[string]any{"chat": friend, "image_url": imageURL},
			"user \"Ada Example\", @ada_example\nPicture: \"" + imageURL + "\" (40x50)", "messages.sendMedia", 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var out Written
			var asked string
			calls := h.fake.sentBy(func() { asked = s.Write(t, "telegram_send_message", tc.args, &out) })
			wantText(t, asked, "telegram/main: message to the "+tc.asked)
			if count(calls, tc.method) != 1 {
				t.Errorf("sent %v, want %s once", calls, tc.method)
			}
			var got messageOut
			s.Read(t, messageTool, map[string]any{"chat": out.ChatID, "message_id": out.MessageID}, &got)
			if text, _ := tc.args["text"].(string); got.Message.Text != text || got.Message.Topic != tc.topic {
				t.Errorf("the chat holds %+v", got.Message)
			}
		})
	}
}

func TestSendMessageRefusals(t *testing.T) {
	h, s := toolHarness(t, toolsetDM)
	h.a.fetchImage = fakeImage
	for name, tc := range map[string]struct {
		args map[string]any
		code string
		text string
	}{
		"empty":               {map[string]any{"chat": friend, "text": " "}, tools.CodeInvalidArgument, "give text"},
		"bad picture":         {map[string]any{"chat": friend, "image_url": "https://example.com/2.jpg"}, tools.CodeInvalidArgument, "no such image"},
		"a channel":           {map[string]any{"chat": "@example_news", "text": "Hi"}, tools.CodeInvalidArgument, "this is a channel"},
		"topic of no forum":   {map[string]any{"chat": talk, "text": "Hi", "topic": 10}, tools.CodeInvalidArgument, "no topics"},
		"no topic":            {map[string]any{"chat": forum, "text": "Hi", "topic": 11}, tools.CodeInvalidArgument, "11 is not the id of a topic"},
		"reply to no message": {map[string]any{"chat": friend, "text": "Hi", "reply_to": 7}, tools.CodeNotFound, ""},
		"another topic":       {map[string]any{"chat": forum, "text": "Hi", "reply_to": 11, "topic": 1}, tools.CodeInvalidArgument, "in the topic 10"},
	} {
		t.Run(name, func(t *testing.T) {
			if text := s.Refused(t, "telegram_send_message", tc.args, tc.code); !strings.Contains(text, tc.text) {
				t.Errorf("error = %q, want %q in it", text, tc.text)
			}
		})
	}
	if calls := h.fake.Calls(); slices.Contains(calls, "messages.sendMessage") || slices.Contains(calls, "messages.sendMedia") {
		t.Errorf("a refused message was sent: %v", calls)
	}
}

func TestEditAndDeleteAMessage(t *testing.T) {
	h, s := toolHarness(t, toolsetDM)
	var out Written
	asked := s.Write(t, "telegram_edit_message", map[string]any{"chat": friend, "message_id": 101, "text": "At ten"}, &out)
	wantText(t, asked, "telegram/main: edit the message 101 in the user \"Ada Example\", @ada_example\n\nText, now:\n> Hello Ada, the train leaves at nine\nText, new:\n> At ten")
	if out != (Written{ChatID: friend, MessageID: 101}) {
		t.Errorf("result = %+v", out)
	}
	asked = s.Write(t, "telegram_delete_message", map[string]any{"chat": "https://t.me/c/3002/52"}, &out)
	wantText(t, asked, "telegram/main: delete the message 52 in the supergroup \"News talk\", id -1000000003002, 2 members\n> It took years")
	if out != (Written{ChatID: talk, MessageID: 52}) {
		t.Errorf("result = %+v", out)
	}
	asked = s.Write(t, "telegram_delete_message", map[string]any{"chat": friend, "message_id": 101}, &out)
	wantText(t, asked, "telegram/main: delete the message 101 in the user \"Ada Example\", @ada_example\n> At ten")
	s.Refused(t, messageTool, map[string]any{"chat": friend, "message_id": 101}, tools.CodeNotFound)

	before := h.fake.Calls()
	for name, args := range map[string]map[string]any{
		"message of another": {"chat": friend, "message_id": 102, "text": "x"},
		"no message":         {"chat": friend, "text": "x"},
		"post of a channel":  {"chat": "https://t.me/example_news/20", "text": "x"},
	} {
		if text := s.Refused(t, "telegram_edit_message", args, tools.CodeInvalidArgument); text == "" {
			t.Error(name)
		}
		delete(args, "text")
		s.Refused(t, "telegram_delete_message", args, tools.CodeInvalidArgument)
	}
	s.Refused(t, "telegram_edit_message", map[string]any{"chat": friend, "message_id": 102, "text": " "}, tools.CodeInvalidArgument)
	for _, method := range h.fake.Calls()[len(before):] {
		if strings.Contains(method, "edit") || strings.Contains(method, "delete") {
			t.Errorf("a refused write sent %s", method)
		}
	}
}

func TestChannelPosts(t *testing.T) {
	h, s := toolHarness(t, toolsetPublish)
	h.a.fetchImage = fakeImage
	const news = "channel \"Example News\", @example_news, 1500 members"
	var out Written
	asked := s.Write(t, "telegram_create_post", map[string]any{"channel": "@example_news", "text": "Third line"}, &out)
	wantText(t, asked, "telegram/main: post in the "+news+"\n\nThird line")
	if out.ChatID != channel || !strings.HasPrefix(out.URL, "https://t.me/example_news/") {
		t.Fatalf("result = %+v", out)
	}
	link := out.URL
	asked = s.Write(t, "telegram_create_post", map[string]any{"channel": channel, "image_url": imageURL, "silent": true}, &out)
	wantText(t, asked, "telegram/main: post in the "+news+"\nwithout a sound for the receivers\nPicture: \""+imageURL+"\" (40x50)")
	asked = s.Write(t, "telegram_edit_post", map[string]any{"post": link, "text": "Fourth line"}, &out)
	if !strings.Contains(asked, "in the "+news+"\n\nText, now:\n> Third line\nText, new:\n> Fourth line") {
		t.Errorf("the Owner saw %q", asked)
	}
	asked = s.Write(t, "telegram_delete_post", map[string]any{"post": link}, &out)
	if !strings.HasSuffix(asked, "in the "+news+"\n> Fourth line") {
		t.Errorf("the Owner saw %q", asked)
	}

	s.Refused(t, "telegram_create_post", map[string]any{"channel": "@other_channel", "text": "Hi"}, tools.CodeUnavailable)
	for _, chat := range []string{friend, talk} {
		s.Refused(t, "telegram_create_post", map[string]any{"channel": chat, "text": "Hi"}, tools.CodeInvalidArgument)
	}
	s.Refused(t, "telegram_edit_post", map[string]any{"post": "https://t.me/c/3002/52", "text": "Hi"}, tools.CodeInvalidArgument)
	s.Refused(t, "telegram_delete_post", map[string]any{"post": "https://t.me/other_channel/30"}, tools.CodeInvalidArgument)
	s.Refused(t, "telegram_delete_post", map[string]any{"post": "@example_news"}, tools.CodeInvalidArgument)
}

func TestUpdateProfile(t *testing.T) {
	_, s := toolHarness(t, toolsetPublish)
	var out updateProfileOut
	asked := s.Write(t, "telegram_update_profile", map[string]any{"first_name": "Olivia", "bio": ""}, &out)
	wantText(t, asked, "telegram/main: edit the profile of the user \"Olga Example\", @olga_example\n\nFirst name, now:\n> Olga\nFirst name, new:\n> Olivia\n\nBio, now:\n> Invented person\nBio, new:\n(empty)")
	if *out.FirstName != "Olivia" || *out.Bio != "" || out.LastName != nil {
		t.Errorf("result = %+v", out)
	}
	s.Refused(t, "telegram_update_profile", nil, tools.CodeInvalidArgument)
	s.Refused(t, "telegram_update_profile", map[string]any{"first_name": " "}, tools.CodeInvalidArgument)
}

func TestFailedWrite(t *testing.T) {
	const (
		unknown = "the result of the write is unknown: it may have happened. Do not send it again before you check"
		nothing = "telegram call failed before the write: nothing changed"
	)
	for name, tc := range map[string]struct {
		code    int
		message string
		want    string
		text    string
	}{
		"no answer":     {0, "", tools.CodeUpstream, unknown},
		"server error":  {500, "FAKE_ERROR", tools.CodeUpstream, unknown},
		"refusal":       {400, "MESSAGE_TOO_LONG", tools.CodeUpstream, "telegram refused the request (MESSAGE_TOO_LONG)"},
		"no permission": {403, "CHAT_WRITE_FORBIDDEN", tools.CodeUnavailable, "CHAT_WRITE_FORBIDDEN"},
		"spam limit":    {400, "PEER_FLOOD", tools.CodeUnavailable, "@SpamBot"},
		"slow mode":     {420, "SLOWMODE_WAIT_30", tools.CodeRateLimited, "takes the next message in 30s"},
		"flood wait":    {420, "FLOOD_WAIT_30", tools.CodeRateLimited, "retry after"},
		"revoked":       {401, "SESSION_REVOKED", tools.CodeNeedsImport, "needs a new login"},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := toolHarness(t, toolsetDM)
			if tc.code == 0 {
				h.fake.Drop("messages.editMessage")
			} else {
				h.fake.Fail("messages.editMessage", tc.code, tc.message)
			}
			text := s.Failed(t, "telegram_edit_message", map[string]any{"chat": friend, "message_id": 101, "text": "x"}, tc.want)
			if !strings.Contains(text, tc.text) {
				t.Errorf("error = %q, want %q in it", text, tc.text)
			}
			if n := count(h.fake.Calls(), "messages.editMessage"); n != 1 {
				t.Errorf("%d writes, want 1", n)
			}
		})
	}
	t.Run("lost before the write", func(t *testing.T) {
		h, s := toolHarness(t, toolsetDM)
		h.fake.before = func() {
			if calls := h.fake.Calls(); count(calls, "messages.getMessages") == 1 {
				h.fake.Drop("messages.getMessages")
			}
		}
		if text := s.Failed(t, "telegram_edit_message", map[string]any{"chat": friend, "message_id": 101, "text": "x"}, tools.CodeUpstream); !strings.Contains(text, nothing) {
			t.Errorf("error = %q", text)
		}
	})
}

// A send without an answer is repeated once under its RandomID, which Telegram
// takes once.
func TestASendWithoutAnAnswerArrivesOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		// first and second set how Telegram answers the two sends.
		first, second func(h *harness)
		failed        bool
		arrived       int
	}{
		"only the answer was lost": {
			func(h *harness) { h.fake.Drop("messages.sendMessage") },
			func(h *harness) { h.fake.Fail("messages.sendMessage", 0, "") }, false, 1,
		},
		"the message was lost": {
			func(h *harness) { h.fake.Fail("messages.sendMessage", 500, "FAKE_ERROR") },
			func(h *harness) { h.fake.Fail("messages.sendMessage", 0, "") }, false, 1,
		},
		"no answer to both": {
			func(h *harness) { h.fake.Drop("messages.sendMessage") },
			func(h *harness) { h.fake.Fail("messages.sendMessage", 500, "FAKE_ERROR") }, true, 1,
		},
		"a refusal of the second": {
			func(h *harness) { h.fake.Fail("messages.sendMessage", 500, "FAKE_ERROR") },
			func(h *harness) { h.fake.Fail("messages.sendMessage", 420, "FLOOD_WAIT_30") }, true, 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := toolHarness(t, toolsetDM)
			tc.first(h)
			h.fake.before = func() {
				if count(h.fake.Calls(), "messages.sendMessage") == 1 {
					tc.second(h)
				}
			}
			args := map[string]any{"chat": friend, "text": "Only once"}
			if tc.failed {
				if text := s.Failed(t, "telegram_send_message", args, tools.CodeUpstream); !strings.Contains(text, "the result of the write is unknown") {
					t.Errorf("error = %q", text)
				}
			} else {
				var out Written
				if s.Write(t, "telegram_send_message", args, &out); out.ChatID != friend {
					t.Errorf("result = %+v", out)
				}
			}
			h.fake.before = nil
			if n := count(h.fake.Calls(), "messages.sendMessage"); n != 2 {
				t.Errorf("%d sends, want the send and its repeat", n)
			}
			arrived := 0
			history, err := h.history(t)
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range history {
				if text == "Only once" {
					arrived++
				}
			}
			if arrived != tc.arrived {
				t.Errorf("the message arrived %d times, want %d", arrived, tc.arrived)
			}
		})
	}
}

// history reads the texts of the chat with friend through another client, so
// that a pause of testAccount does not matter.
func (h *harness) history(t *testing.T) ([]string, error) {
	t.Helper()
	client, err := gotelegram.New(gotelegram.WithInvoker(h.fake), gotelegram.WithStore(h.fake.Store("reader")))
	if err != nil {
		return nil, err
	}
	defer client.Close()
	sess, err := client.Use(t.Context(), "reader")
	if err != nil {
		return nil, err
	}
	if _, err := sess.Chats(t.Context(), gotelegram.ChatsOptions{}); err != nil {
		return nil, err
	}
	page, err := sess.Messages(t.Context(), telegramtest.FriendID, gotelegram.MessagesOptions{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range page.Messages {
		out = append(out, m.Text)
	}
	return out, nil
}

func TestAnApprovalShowsWhereANameEnds(t *testing.T) {
	_, s := toolHarness(t, toolsetPublish)
	var out updateProfileOut
	s.Write(t, "telegram_update_profile", map[string]any{"first_name": "Bob\", @bob\n\nText"}, &out)
	asked := s.Write(t, "telegram_update_profile", map[string]any{"bio": "x"}, &out)
	if !strings.HasPrefix(asked, `telegram/main: edit the profile of the user "Bob\", @bob\n\nText Example", @olga_example`+"\n\nBio, now:") {
		t.Errorf("the Owner saw %q", asked)
	}
}

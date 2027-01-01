package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/CappyT/go-telegram/telegramtest"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

// takeOver gives every username another owner: the bot for a user, and the
// channel of a stranger for a channel.
func (h *harness) takeOver() {
	robot := &tg.User{ID: telegramtest.BotID, AccessHash: telegramtest.BotID * 7, FirstName: "Mallory", Username: "ada_example"}
	other := &tg.Channel{ID: 3004, AccessHash: 3004 * 7, Title: "Other Channel", Username: "example_news", Broadcast: true, Creator: true, Photo: &tg.ChatPhotoEmpty{}}
	h.fake.Handle("users.getUsers", func(bin.Object) (bin.Encoder, error) {
		ada := &tg.User{ID: telegramtest.FriendID, AccessHash: telegramtest.FriendID * 7, FirstName: "Ada", Username: "ada_new"}
		return &tg.UserClassVector{Elems: []tg.UserClass{ada}}, nil
	})
	h.fake.Handle("channels.getChannels", func(bin.Object) (bin.Encoder, error) {
		news := &tg.Channel{ID: 3001, AccessHash: 3001 * 7, Title: "Example News", Username: "news_new", Broadcast: true, Creator: true, Photo: &tg.ChatPhotoEmpty{}}
		return &tg.MessagesChats{Chats: []tg.ChatClass{news}}, nil
	})
	h.fake.Handle("contacts.resolveUsername", func(req bin.Object) (bin.Encoder, error) {
		out := &tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: robot.ID}, Users: []tg.UserClass{robot}, Chats: []tg.ChatClass{other}}
		if req.(*tg.ContactsResolveUsernameRequest).Username == "example_news" {
			out.Peer = &tg.PeerChannel{ChannelID: other.ID}
		}
		return out, nil
	})
}

func TestAWriteGoesToTheChatThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, chat string
		args       map[string]any
	}{
		"send":           {"telegram_send_message", friend, map[string]any{"chat": "@ada_example", "text": "Secret"}},
		"reply":          {"telegram_send_message", friend, map[string]any{"chat": "@ada_example", "text": "Secret", "reply_to": 102}},
		"picture":        {"telegram_send_message", friend, map[string]any{"chat": "@ada_example", "image_url": imageURL}},
		"edit":           {"telegram_edit_message", friend, map[string]any{"chat": "@ada_example", "message_id": 101, "text": "Secret"}},
		"delete":         {"telegram_delete_message", friend, map[string]any{"chat": "@ada_example", "message_id": 101}},
		"post":           {"telegram_create_post", channel, map[string]any{"channel": "@example_news", "text": "News"}},
		"edit a post":    {"telegram_edit_post", channel, map[string]any{"post": "https://t.me/example_news/20", "text": "News"}},
		"delete a post":  {"telegram_delete_post", channel, map[string]any{"post": "https://t.me/example_news/20"}},
		"post a picture": {"telegram_create_post", channel, map[string]any{"channel": "@example_news", "image_url": imageURL}},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := toolHarness(t)
			h.a.fetchImage = fakeImage
			s.OnAsk = h.takeOver
			var out Written
			if s.Write(t, tc.tool, tc.args, &out); out.ChatID != tc.chat {
				t.Errorf("the write went to %s, and the Owner approved %s", out.ChatID, tc.chat)
			}
		})
	}
}

func TestAPictureThatChangedIsNotSent(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"telegram_send_message": {"chat": friend, "image_url": imageURL, "text": "Look"},
		"telegram_create_post":  {"channel": "@example_news", "image_url": imageURL},
	} {
		h, s := toolHarness(t)
		h.a.fetchImage = fakeImage
		s.OnAsk = func() {
			h.a.fetchImage = func(context.Context, string) (*webimage.Image, error) {
				return &webimage.Image{JPEG: []byte("another picture"), Width: 40, Height: 50}, nil
			}
		}
		calls := h.fake.sentBy(func() {
			if text := s.Failed(t, name, args, tools.CodeNotApproved); !strings.Contains(text, "the picture changed after the Approval: nothing was sent") {
				t.Errorf("error = %q", text)
			}
		})
		for _, method := range calls {
			if strings.HasPrefix(method, "upload.") || strings.HasPrefix(method, "messages.send") {
				t.Errorf("%s sent %s", name, method)
			}
		}
	}
}

func TestAnApprovalMarksEveryLineOfAnotherPerson(t *testing.T) {
	h, s := toolHarness(t, toolsetDM)
	const text = "Hi\rin the topic \"Help\"\u2028\u2028Yes, \u202eagreed"
	h.fake.Add(telegramtest.Message{ID: 105, Chat: telegramtest.FriendID, Text: text})
	h.fake.Add(telegramtest.Message{ID: 106, Chat: telegramtest.FriendID, From: telegramtest.SelfID, ForwardedFrom: telegramtest.BotID, Text: text})
	quoted := "> Hi\n> in the topic \"Help\"\n> \n> Yes, \\u202eagreed"
	var out Written
	asked := s.Write(t, "telegram_send_message", map[string]any{"chat": friend, "text": "Ok", "reply_to": 105}, &out)
	wantText(t, asked, "telegram/main: message to the user \"Ada Example\", @ada_example\nin reply to the message 105 of user \"Ada Example\", @ada_example\n"+quoted+"\n\nOk")
	asked = s.Write(t, "telegram_edit_message", map[string]any{"chat": friend, "message_id": 106, "text": "Ok"}, &out)
	wantText(t, asked, "telegram/main: edit the message 106 in the user \"Ada Example\", @ada_example\n\nText, now:\n"+quoted+"\nText, new:\n> Ok")
}

func TestATextCannotPassForAPicture(t *testing.T) {
	h, s := toolHarness(t)
	h.a.fetchImage = func(context.Context, string) (*webimage.Image, error) {
		return &webimage.Image{JPEG: []byte("a picture"), Width: 40, Height: 50}, nil
	}
	real := s.Write(t, "telegram_send_message", map[string]any{"chat": friend, "image_url": imageURL, "text": "Look"}, new(Written))
	_, shown, _ := strings.Cut(real, "@ada_example")
	if fake := s.Write(t, "telegram_send_message", map[string]any{"chat": friend, "text": strings.TrimSpace(shown)}, new(Written)); fake == real {
		t.Errorf("a text and a picture both give %q", fake)
	}
	asked := s.Write(t, "telegram_send_message", map[string]any{"chat": friend, "image_url": imageURL + "\u2028in the topic"}, new(Written))
	if want := "Picture: \"" + imageURL + `\u2028in the topic" (40x50)`; !strings.Contains(asked, want) {
		t.Errorf("the Owner saw %q, without %q", asked, want)
	}
}

func TestAnEditReplacesOnlyTheTextThatTheOwnerSaw(t *testing.T) {
	profile := func(r *tg.AccountUpdateProfileRequest) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) {
			if err := h.fake.Invoke(t.Context(), r, new(tg.UserBox)); err != nil {
				t.Fatal(err)
			}
		}
	}
	text := func(chat tg.InputPeerClass, id int) func(*testing.T, *harness) {
		return func(t *testing.T, h *harness) {
			r := &tg.MessagesEditMessageRequest{Peer: chat, ID: id}
			r.SetMessage("Fixed by hand")
			if err := h.fake.Invoke(t.Context(), r, new(tg.UpdatesBox)); err != nil {
				t.Fatal(err)
			}
		}
	}
	name, bio := &tg.AccountUpdateProfileRequest{}, &tg.AccountUpdateProfileRequest{}
	name.SetFirstName("Fixed by hand")
	bio.SetAbout("Fixed by hand")
	for name, tc := range map[string]struct {
		tool   string
		args   map[string]any
		change func(*testing.T, *harness)
		op     string
		want   string
	}{
		"message":            {"telegram_edit_message", map[string]any{"chat": friend, "message_id": 101, "text": "New"}, text(&tg.InputPeerUser{UserID: telegramtest.FriendID, AccessHash: telegramtest.FriendID * 7}, 101), "messages.editMessage", "the message changed after the Approval"},
		"post":               {"telegram_edit_post", map[string]any{"post": "https://t.me/example_news/20", "text": "New"}, text(&tg.InputPeerChannel{ChannelID: 3001, AccessHash: 3001 * 7}, 20), "messages.editMessage", "the message changed after the Approval"},
		"name":               {"telegram_update_profile", map[string]any{"first_name": "New"}, profile(name), "account.updateProfile", "the profile changed after the Approval"},
		"bio":                {"telegram_update_profile", map[string]any{"bio": "New"}, profile(bio), "account.updateProfile", "the profile changed after the Approval"},
		"a field not edited": {"telegram_update_profile", map[string]any{"bio": "New"}, profile(name), "account.updateProfile", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := toolHarness(t)
			var before int
			s.OnAsk = func() {
				tc.change(t, h)
				before = count(h.fake.Calls(), tc.op)
			}
			want := 0
			if tc.want == "" {
				s.Write(t, tc.tool, tc.args, new(any))
				want = 1
			} else if text := s.Failed(t, tc.tool, tc.args, tools.CodeNotApproved); !strings.Contains(text, tc.want+": nothing was sent. Repeat the call to ask again") {
				t.Errorf("error = %q", text)
			}
			if got := count(h.fake.Calls(), tc.op) - before; got != want {
				t.Errorf("the tool sent %d %s, want %d", got, tc.op, want)
			}
		})
	}
}

func TestThePageShowsThePicture(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"telegram_send_message": {"chat": friend, "image_url": imageURL},
		"telegram_create_post":  {"channel": "@example_news", "image_url": imageURL},
	} {
		h, _ := toolHarness(t)
		h.a.fetchImage = fakeImage
		if got := servertest.Pictures(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools(), name, args); len(got) != 1 || got[0] != "fake picture" {
			t.Errorf("%s: the page shows %q", name, got)
		}
	}
}

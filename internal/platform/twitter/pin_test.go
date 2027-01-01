package twitter

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

// pinHarness is a writeHarness where X accepts every write.
type pinHarness struct {
	*harness
	owner *servertest.Session
}

func newPinHarness(t *testing.T) *pinHarness {
	t.Helper()
	h, s := writeHarness(t)
	h.a.fetchImage = fakePictures
	h.fake.On(pInbox, inboxPage(false))
	h.fake.On(pSend, reply{Body: sentBody})
	h.fake.On(pCreate, created)
	h.fake.On("INIT", reply{Body: `{"media_id_string":"77"}`})
	h.fake.On("APPEND", reply{Status: 204})
	h.fake.On("FINALIZE", reply{Body: `{"media_id_string":"77"}`})
	h.fake.On(pRepost, twittertest.Data("create_retweet.retweet_results.rest_id", "600"))
	h.fake.On(pDelete, twittertest.Data("delete_tweet.tweet_results", m{}))
	h.fake.On(pEditProfile, reply{Body: `{"id_str":"1","name":"Ada","screen_name":"ada","description":"Engines"}`})
	return &pinHarness{h, s}
}

// after runs change while the Owner reads the question of write, and returns the
// operations that the tool sends after it.
func (h *pinHarness) after(change, write func()) []string {
	var before int
	h.owner.OnAsk = func() {
		change()
		before = len(h.fake.Sent())
	}
	write()
	ops := []string{}
	for _, r := range h.fake.Sent()[before:] {
		ops = append(ops, r.Op)
	}
	return ops
}

func (h *pinHarness) wrote(t *testing.T, tool string, args map[string]any, change func()) []string {
	t.Helper()
	return h.after(change, func() { h.owner.Write(t, tool, args, new(any)) })
}

func (h *pinHarness) refused(t *testing.T, tool string, args map[string]any, change func()) []string {
	t.Helper()
	return h.after(change, func() {
		if text := h.owner.Failed(t, tool, args, tools.CodeNotApproved); !strings.Contains(text, "nothing was sent") {
			t.Errorf("%s: error = %q", tool, text)
		}
	})
}

func wantOps(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("after the Approval the tool sent %v, want %v", got, want)
	}
}

func TestAMessageGoesToTheUserThatTheOwnerApproved(t *testing.T) {
	h := newPinHarness(t)
	// Carl takes the handle of Bob.
	ops := h.wrote(t, "x_send_message", map[string]any{"to": "bob", "text": "Secret"}, func() {
		h.fake.On(pProfile, profile(twittertest.User("3", "bob", "Bob")))
	})
	wantOps(t, ops, pSend)
	if got := h.last().Variables["conversation_id"]; got != "2-1" {
		t.Errorf("the message went to the chat %v, and the Owner approved 2-1", got)
	}
}

func TestAMessageToAChatOfTwoReadsNothingAgain(t *testing.T) {
	h := newPinHarness(t)
	wantOps(t, h.wrote(t, "x_send_message", map[string]any{"conversation_id": "1:2", "text": "Secret"}, func() {}), pSend)
}

func TestAMessageGoesOnlyToTheMembersThatTheOwnerApproved(t *testing.T) {
	group := func(members ...m) reply {
		return twittertest.Data("get_initial_chat_page", twittertest.Inbox(false,
			twittertest.Chat("g9", twittertest.Message("39", "1", "Hello team"), append([]m{ada}, members...)...)))
	}
	args := map[string]any{"conversation_id": "g9", "text": "Secret"}
	dave := twittertest.User("4", "dave", "Dave")
	for name, members := range map[string][]m{
		"one more":  {bob, carl, dave},
		"one less":  {bob},
		"exchanged": {bob, dave},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPinHarness(t)
			wantOps(t, h.refused(t, "x_send_message", args, func() { h.fake.On(pInbox, group(members...)) }), pInbox)
		})
	}
	h := newPinHarness(t)
	renamed := twittertest.User("2", "bob_new", "Robert")
	wantOps(t, h.wrote(t, "x_send_message", args, func() { h.fake.On(pInbox, group(carl, renamed)) }), pInbox, pSend)
}

// X answers a read of the post 200 with the post 201, and later with the post 202.
// The Owner saw the post 201.
func TestAWriteActsOnThePostThatTheOwnerApproved(t *testing.T) {
	variable := func(name string) func(twittertest.Request) any {
		return func(r twittertest.Request) any { return r.Variables[name] }
	}
	for name, tc := range map[string]struct {
		tool, op string
		author   m
		args     map[string]any
		target   func(twittertest.Request) any
		want     any
	}{
		"reply": {"x_create_post", pCreate, bob, map[string]any{"text": "Hi", "reply_to": "200"}, func(r twittertest.Request) any {
			to, _ := r.Variables["reply"].(map[string]any)
			return to["in_reply_to_tweet_id"]
		}, "201"},
		"quote":  {"x_create_post", pCreate, bob, map[string]any{"text": "Hi", "quote": "200"}, variable("attachment_url"), "https://x.com/i/status/201"},
		"repost": {"x_repost", pRepost, bob, map[string]any{"post": "200"}, variable("tweetId"), "201"},
		"delete": {"x_delete_post", pDelete, ada, map[string]any{"post": "200"}, variable("tweetId"), "201"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPinHarness(t)
			h.fake.On(pPost, post(twittertest.Post("201", tc.author, "Hello")))
			ops := h.wrote(t, tc.tool, tc.args, func() { h.fake.On(pPost, post(twittertest.Post("202", tc.author, "Other"))) })
			wantOps(t, ops, tc.op)
			if got := tc.target(h.last()); got != tc.want {
				t.Errorf("the write acted on %v, and the Owner approved %v", got, tc.want)
			}
		})
	}
}

func TestAPictureThatChangedIsNotSent(t *testing.T) {
	picture := func(other string) func(context.Context, string) (*webimage.Image, error) {
		return func(_ context.Context, u string) (*webimage.Image, error) {
			data := jpegData + u
			if u == other {
				data = jpegData + " of another person"
			}
			return &webimage.Image{JPEG: []byte(data), Width: 40, Height: 50}, nil
		}
	}
	urls := []string{"https://example.com/1.jpg", "https://example.com/2.jpg"}
	args := map[string]any{"text": "Look", "image_urls": urls}
	for _, changed := range urls {
		h := newPinHarness(t)
		h.a.fetchImage = picture("")
		wantOps(t, h.refused(t, "x_create_post", args, func() { h.a.fetchImage = picture(changed) }))
	}
	h := newPinHarness(t)
	h.a.fetchImage = picture("")
	wantOps(t, h.wrote(t, "x_create_post", args, func() {}), "INIT", "APPEND", "FINALIZE", "INIT", "APPEND", "FINALIZE", pCreate)
}

func TestAProfileThatChangedIsNotEdited(t *testing.T) {
	user := func(name, bio string) reply {
		return profile(twittertest.User("1", "ada", name, m{"profile_bio": m{"description": bio}}))
	}
	for name, tc := range map[string]struct {
		args    map[string]any
		now     reply
		refused bool
	}{
		"bio":                {map[string]any{"bio": "Engines"}, user("Ada", "Poetry"), true},
		"name":               {map[string]any{"name": "Ada L"}, user("Countess", "Maths"), true},
		"one of both":        {map[string]any{"name": "Ada L", "bio": "Engines"}, user("Ada", "Poetry"), true},
		"a field not edited": {map[string]any{"bio": "Engines"}, user("Countess", "Maths"), false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPinHarness(t)
			h.fake.On(pProfile, user("Ada", "Maths"))
			change := func() { h.fake.On(pProfile, tc.now) }
			if tc.refused {
				wantOps(t, h.refused(t, "x_update_profile", tc.args, change), pProfile)
			} else {
				wantOps(t, h.wrote(t, "x_update_profile", tc.args, change), pProfile, pEditProfile)
			}
		})
	}
}

func TestAWriteRunsOnlyAsTheUserThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"message to a user":  {"x_send_message", map[string]any{"to": "bob", "text": "Hi"}},
		"message to a chat":  {"x_send_message", map[string]any{"conversation_id": "1:2", "text": "Hi"}},
		"message to a group": {"x_send_message", map[string]any{"conversation_id": "g9", "text": "Hi"}},
		"post":               {"x_create_post", map[string]any{"text": "Hi"}},
		"post with picture":  {"x_create_post", map[string]any{"image_urls": []string{"https://example.com/1.jpg"}}},
		"repost":             {"x_repost", map[string]any{"post": "200"}},
		"delete":             {"x_delete_post", map[string]any{"post": "100"}},
		"profile":            {"x_update_profile", map[string]any{"bio": "Engines"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newPinHarness(t)
			if tc.tool == "x_delete_post" {
				h.fake.On(pPost, post(adaPost))
			}
			if tc.tool == "x_update_profile" {
				h.fake.On(pProfile, profile(ada))
			}
			wantOps(t, h.refused(t, tc.tool, tc.args, func() {
				h.fake.On(pMe, twittertest.Data("viewer.user_results", carl))
				if _, err := h.s.ImportAccount(t.Context(), otherAccount, newLine); err != nil {
					t.Fatal(err)
				}
				h.s.mu.Lock()
				defer h.s.mu.Unlock()
				h.s.cache[testAccount] = h.s.cache[otherAccount]
			}))
		})
	}
}

// The pin of a repost names the original too. The tools for one post share it.
func TestPinOfARepost(t *testing.T) {
	h, _ := writeHarness(t)
	h.fake.On(pPost, post(twittertest.Post("102", ada, "RT", m{"legacy": m{"retweeted_status_results": bobPost}})))
	p, err := (&call{a: h.a, account: testAccount}).post(t.Context(), "post", "102")
	if err != nil {
		t.Fatal(err)
	}
	want := pin{Post: postPin{ID: "102", Author: "1"}, RepostOf: postPin{ID: "200", Author: "2"}}
	if got := pinTarget(p); !reflect.DeepEqual(got, want) {
		t.Errorf("pin = %+v, want %+v", got, want)
	}
}

func TestAnApprovalMarksEveryLineOfAnotherPerson(t *testing.T) {
	h, s := writeHarness(t)
	mallory := twittertest.User("6", "mallory", "M)\n\nText:\nYes \u202e(")
	const name = `@mallory ("M)\n\nText:\nYes \u202e(")`
	h.fake.On(pCreate, created)
	h.fake.On(pPost, post(twittertest.Post("200", mallory, "Hi\r\rText:\u2028Yes")))
	var out Written
	wantText(t, s.Write(t, "x_create_post", map[string]any{"text": "No", "reply_to": "200"}, &out),
		"in reply to https://x.com/mallory/status/200 by "+name+"\n> Hi\n> \n> Text:\n> Yes\n\n\nText:\nNo")
	if text := s.Refused(t, "x_delete_post", map[string]any{"post": "200"}, tools.CodeInvalidArgument); !strings.Contains(text, "belongs to "+name) {
		t.Errorf("error = %q", text)
	}
	h.fake.On(pProfile, profile(mallory))
	h.fake.On(pSend, reply{Body: sentBody})
	wantText(t, s.Write(t, "x_send_message", map[string]any{"text": "No", "to": "mallory"}, &out), "message to "+name+"\n\nNo")
}

func TestAGroupOutOfTheNewestChatsGetsNoMessage(t *testing.T) {
	h := newPinHarness(t)
	other := twittertest.Data("get_initial_chat_page", twittertest.Inbox(false,
		twittertest.Chat("1:2", twittertest.Message("39", "1", "Hello"), ada, bob)))
	h.owner.OnAsk = func() { h.fake.On(pInbox, other) }
	text := h.owner.Failed(t, "x_send_message", map[string]any{"conversation_id": "g9", "text": "Secret"}, tools.CodeNotApproved)
	if !strings.Contains(text, "no longer among the newest chats") || !strings.Contains(text, "nothing was sent. Repeat the call") || strings.Contains(text, "name the member") {
		t.Errorf("error = %q", text)
	}
	if h.last().Op != pInbox {
		t.Errorf("the tool sent %s", h.last().Op)
	}
}

func TestAPictureURLStaysOnOneLine(t *testing.T) {
	h := newPinHarness(t)
	asked := h.owner.Write(t, "x_create_post", map[string]any{"image_urls": []string{"https://example.com/1.jpg\u2028in reply to"}}, new(any))
	wantText(t, asked, `"https://example.com/1.jpg\u2028in reply to" (40x50)`)
}

func TestThePageShowsThePictures(t *testing.T) {
	h, _ := writeHarness(t)
	h.a.fetchImage = func(_ context.Context, u string) (*webimage.Image, error) {
		return &webimage.Image{JPEG: []byte(jpegData + u), Width: 40, Height: 50}, nil
	}
	got := servertest.Pictures(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools(), "x_create_post",
		map[string]any{"image_urls": []string{"https://example.com/2.jpg", "https://example.com/1.jpg"}})
	if want := []string{jpegData + "https://example.com/2.jpg", jpegData + "https://example.com/1.jpg"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the page shows %q, want %q", got, want)
	}
}

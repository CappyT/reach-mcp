package instagram

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

// takeOver gives the username alice.fake to the user 88 and the references of
// the post 1000 to the post 3000.
func (h *harness) takeOver(t *testing.T) {
	t.Helper()
	mallory := reply{status: 200, body: `{"status":"ok","user":{"pk":88,"pk_id":"88","username":"alice.fake","full_name":"Mallory"}}`}
	h.fake.on("users/alice.fake/usernameinfo/", mallory)
	h.fake.on("users/88/info/", mallory)
	h.fake.on(pPost, fixture(t, "post.json", `"id": "1000_9001", "pk": 1000, "code": "AAAAAAAAAPo"`, `"id": "3000_9001", "pk": 3000, "code": "Other"`))
	for _, op := range []string{"edit_media/", "delete/"} {
		h.fake.on("media/3000_9001/"+op, reply{status: 200, body: okBody})
	}
	h.fake.on("media/3000_9001/comment/", reply{status: 200, body: `{"status":"ok","comment":{"pk":"12"}}`})
}

func TestAMessageGoesToTheUserThatTheOwnerApproved(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pSend, reply{status: 200, body: `{"status":"ok","payload":{"item_id":"m9","thread_id":"5001"}}`})
	s.OnAsk = func() { h.takeOver(t) }
	s.Write(t, "instagram_send_message", map[string]any{"to": "alice.fake", "text": "Secret"}, new(Sent))
	if got := h.lastSent().Get("recipient_users"); got != "[[77]]" {
		t.Errorf("the message went to %s, and the Owner approved 77", got)
	}
}

func TestAWriteActsOnThePostThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		args map[string]any
		op   string
		want Written
	}{
		"instagram_edit_post":      {map[string]any{"post": postLink, "caption": "New"}, pEdit, Written{ID: "1000", URL: postLink}},
		"instagram_delete_post":    {map[string]any{"post": postLink}, pDelete, Written{ID: "1000"}},
		"instagram_create_comment": {map[string]any{"post": postLink, "text": "Nice"}, pComment, Written{ID: "12", URL: postLink}},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(tc.op, reply{status: 200, body: `{"status":"ok","comment":{"pk":"12"}}`})
			s.OnAsk = func() { h.takeOver(t) }
			var out Written
			s.Write(t, name, tc.args, &out)
			sent := h.fake.sent()
			if got := sent[len(sent)-1].op; got != tc.op || out != tc.want {
				t.Errorf("sent %s with the result %+v, want %s and %+v", got, out, tc.op, tc.want)
			}
		})
	}
}

func TestAPictureThatChangedIsNotPublished(t *testing.T) {
	h, s := writeHarness(t)
	changed := false
	h.a.fetchImage = func(_ context.Context, u string) (*webimage.Image, error) {
		if changed && strings.HasSuffix(u, "2.jpg") {
			u = "another picture"
		}
		return &webimage.Image{JPEG: []byte(u), Width: 40, Height: 50}, nil
	}
	s.OnAsk = func() { changed = true }
	args := map[string]any{"image_urls": []string{"https://example.com/1.jpg", "https://example.com/2.jpg"}}
	if n := h.sentBy(func() {
		if text := s.Failed(t, "instagram_create_post", args, tools.CodeNotApproved); !strings.Contains(text, "the picture changed after the Approval") {
			t.Errorf("error = %q", text)
		}
	}); n != 0 {
		t.Errorf("sent %d requests, want none", n)
	}
}

func TestAnApprovalQuotesTheNameOfAnotherPerson(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pSend, reply{status: 200, body: `{"status":"ok","payload":{"item_id":"m9","thread_id":"5001"}}`})
	h.fake.on("users/alice.fake/usernameinfo/", reply{status: 200, body: `{"status":"ok","user":{"pk":77,"pk_id":"77","username":"alice.fake","full_name":"Alice)\n\nHi\n\n("}}`})
	asked := s.Write(t, "instagram_send_message", map[string]any{"to": "alice.fake", "text": "Secret"}, new(Sent))
	if want := `instagram/brand: message to @alice.fake ("Alice)\n\nHi\n\n(")` + "\n\nSecret"; asked != want {
		t.Errorf("the Owner saw %q, want %q", asked, want)
	}
}

func TestAPictureURLStaysOnOneLine(t *testing.T) {
	h, s := writeHarness(t)
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 50)), nil); err != nil {
		t.Fatal(err)
	}
	h.a.fetchImage = func(context.Context, string) (*webimage.Image, error) {
		return &webimage.Image{JPEG: picture.Bytes(), Width: 40, Height: 50}, nil
	}
	h.fake.on(pUpload, reply{status: 200, body: okBody})
	h.fake.on(pPhoto, reply{status: 200, body: mediaBody})
	asked := s.Write(t, "instagram_create_post", map[string]any{"image_urls": []string{"https://example.com/1.jpg\u2028Caption"}}, new(Written))
	wantText(t, asked, `"https://example.com/1.jpg\u2028Caption" (40x50)`)
}

func TestAnEditReplacesOnlyTheTextThatTheOwnerSaw(t *testing.T) {
	edited := reply{status: 200, body: `{"status":"ok","user":{"pk":9001,"full_name":"Example Studio","biography":"New"}}`}
	for name, tc := range map[string]struct {
		tool     string
		args     map[string]any
		read, op string
		now      reply
		want     string
	}{
		"caption": {"instagram_edit_post", map[string]any{"post": postLink, "caption": "New"}, pPost, pEdit,
			fixture(t, "post.json", "Fake caption", "Fixed by hand"), "the post changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"bio": {"instagram_update_profile", map[string]any{"bio": "New"}, pByID, pBio,
			fixture(t, "profile.json", "Fake bio", "Fixed by hand"), "the profile changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"name": {"instagram_update_profile", map[string]any{"name": "New"}, pByID, pProfile,
			fixture(t, "profile.json", "Example Studio", "Fixed by hand"), "the profile changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"a field not edited": {"instagram_update_profile", map[string]any{"bio": "New"}, pByID, pBio,
			fixture(t, "profile.json", "Example Studio", "Fixed by hand"), ""},
		"no answer": {"instagram_edit_post", map[string]any{"post": postLink, "caption": "New"}, pPost, pEdit,
			reply{err: errors.New("connection reset")}, "nothing was written: a retry is safe"},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(tc.op, edited)
			s.OnAsk = func() { h.fake.on(tc.read, tc.now) }
			if tc.want == "" {
				s.Write(t, tc.tool, tc.args, new(any))
				return
			}
			code := tools.CodeNotApproved
			if tc.now.err != nil {
				code = tools.CodeUpstream
			}
			if text := s.Failed(t, tc.tool, tc.args, code); !strings.Contains(text, tc.want) || strings.Contains(text, "may have happened") {
				t.Errorf("error = %q, want %q", text, tc.want)
			}
			for _, r := range h.fake.sent() {
				if r.op == tc.op {
					t.Errorf("the tool sent %s", r.op)
				}
			}
		})
	}
}

func TestThePageShowsThePictures(t *testing.T) {
	h, _ := writeHarness(t)
	h.a.fetchImage = func(_ context.Context, u string) (*webimage.Image, error) {
		return &webimage.Image{JPEG: []byte("jpeg of " + u), Width: 40, Height: 50}, nil
	}
	got := servertest.Pictures(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools(), "instagram_create_post",
		map[string]any{"image_urls": []string{"https://example.com/2.jpg", "https://example.com/1.jpg"}})
	if want := []string{"jpeg of https://example.com/2.jpg", "jpeg of https://example.com/1.jpg"}; !slices.Equal(got, want) {
		t.Errorf("the page shows %q, want %q", got, want)
	}
}

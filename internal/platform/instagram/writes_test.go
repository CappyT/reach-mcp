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

	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

const (
	okBody    = `{"status":"ok"}`
	mediaBody = `{"status":"ok","media":{"id":"2000_9001","pk":2000,"code":"New","media_type":1}}`
	postLink  = siteURL + "p/AAAAAAAAAPo/"
)

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("the Owner saw %q, without %q", text, p)
		}
	}
}

func TestCreatePost(t *testing.T) {
	h, s := writeHarness(t)
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 50)), nil); err != nil {
		t.Fatal(err)
	}
	h.a.fetchImage = func(_ context.Context, u string) (*webimage.Image, error) {
		if strings.HasSuffix(u, "none.jpg") {
			return nil, tools.Invalid("no such image")
		}
		return &webimage.Image{JPEG: picture.Bytes(), Width: 40, Height: 50}, nil
	}
	h.fake.on(pUpload, reply{status: 200, body: okBody})
	h.fake.on(pPhoto, reply{status: 200, body: mediaBody})
	h.fake.on(pCarousel, reply{status: 200, body: mediaBody})

	for op, urls := range map[string][]string{
		pPhoto:    {"https://example.com/1.jpg"},
		pCarousel: {"https://example.com/1.jpg", "https://example.com/2.jpg"},
	} {
		var out Written
		before := len(h.fake.sent())
		asked := s.Write(t, "instagram_create_post", map[string]any{"image_urls": urls, "caption": "Hello"}, &out)
		wantText(t, asked, append(urls, "40x50", "Hello")...)
		if out != (Written{ID: "2000", URL: siteURL + "p/New/"}) {
			t.Errorf("result = %+v", out)
		}
		sent := h.fake.sent()[before:]
		if len(sent) != len(urls)+1 || sent[0].op != pUpload || sent[0].params.Get("body") != picture.String() ||
			sent[len(urls)].op != op || h.lastSent().Get("caption") != "Hello" {
			t.Errorf("%s: sent %d requests, the last %s %v", op, len(sent), sent[len(sent)-1].op, h.lastSent())
		}
	}
	s.Refused(t, "instagram_create_post", map[string]any{"image_urls": []string{"https://example.com/none.jpg"}}, tools.CodeInvalidArgument)
}

func TestEditAndDeleteAnOwnPost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pEdit, reply{status: 200, body: okBody})
	h.fake.on(pDelete, reply{status: 200, body: okBody})
	var out Written
	asked := s.Write(t, "instagram_edit_post", map[string]any{"post": postLink, "caption": "New caption"}, &out)
	wantText(t, asked, postLink, "Caption, now:\n> Fake caption", "Caption, new:\n> New caption")
	if got := h.lastSent().Get("caption_text"); got != "New caption" || out != (Written{ID: "1000", URL: postLink}) {
		t.Errorf("sent caption %q, result %+v", got, out)
	}
	asked = s.Write(t, "instagram_delete_post", map[string]any{"post": "1000"}, &out)
	wantText(t, asked, "delete the post "+postLink, "> Fake caption")
	if got := h.lastSent().Get("media_id"); got != "1000_9001" {
		t.Errorf("deleted %q", got)
	}

	h.fake.on(pDelete, badRequest)
	if text := s.Failed(t, "instagram_delete_post", map[string]any{"post": "1000"}, tools.CodeUpstream); !strings.Contains(text, "something went wrong") {
		t.Errorf("error = %q", text)
	}
	h.fake.on(pPost, fixture(t, "post.json", `"pk": 9001`, `"pk": 77`))
	s.Refused(t, "instagram_edit_post", map[string]any{"post": "1000", "caption": "x"}, tools.CodeInvalidArgument)
	s.Refused(t, "instagram_delete_post", map[string]any{"post": "1000"}, tools.CodeInvalidArgument)
}

func TestCreateComment(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pComment, reply{status: 200, body: `{"status":"ok","comment":{"pk":"12","text":"Nice"}}`})
	h.fake.on(pReplies, fixture(t, "replies.json", `"parent_comment": {"pk": "8"}`, `"parent_comment": {"pk": "8", "text": "Fake question", "user": {"pk": 77, "username": "alice.fake"}}`))
	var out Written
	asked := s.Write(t, "instagram_create_comment", map[string]any{"post": "1000", "text": "Nice"}, &out)
	wantText(t, asked, "comment on the post "+postLink, "> Fake caption", "Comment:\nNice")
	if form := h.lastSent(); form.Get("comment_text") != "Nice" || form.Has("replied_to_comment_id") || out != (Written{ID: "12", URL: postLink}) {
		t.Errorf("sent %v, result %+v", form, out)
	}
	asked = s.Write(t, "instagram_create_comment", map[string]any{"post": "1000", "text": "Nice", "reply_to": "8"}, &out)
	wantText(t, asked, "reply to the comment of alice.fake", "> Fake question")
	if got := h.lastSent().Get("replied_to_comment_id"); got != "8" {
		t.Errorf("replied to %q", got)
	}
	s.Refused(t, "instagram_create_comment", map[string]any{"post": "1000", "text": " "}, tools.CodeInvalidArgument)
	s.Refused(t, "instagram_create_comment", map[string]any{"post": "1000", "text": "x", "reply_to": "c8"}, tools.CodeInvalidArgument)

	h.fake.on(pComment, reply{err: errors.New("connection reset")})
	if text := s.Failed(t, "instagram_create_comment", map[string]any{"post": "1000", "text": "Nice"}, tools.CodeUpstream); !strings.Contains(text, "may have happened") {
		t.Errorf("error = %q", text)
	}
}

func TestUpdateProfile(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pBio, reply{status: 200, body: `{"status":"ok","user":{"pk":9001,"full_name":"Example Studio","biography":"New bio"}}`})
	h.fake.on(pProfile, reply{status: 200, body: `{"status":"ok","user":{"pk":9001,"full_name":"New name","biography":"Fake bio"}}`})
	h.fake.on(pMe, reply{status: 200, body: `{"status":"ok","user":{"pk":9001,"username":"example.studio","full_name":"Example Studio","biography":"Fake bio","email":"studio@example.com","phone_number":""}}`})
	var out updateProfileOut
	asked := s.Write(t, "instagram_update_profile", map[string]any{"bio": "New bio"}, &out)
	wantText(t, asked, "Bio, now:\n> Fake bio", "Bio, new:\n> New bio")
	if strings.Contains(asked, "Name, ") || h.lastSent().Get("raw_text") != "New bio" || out.Bio != "New bio" {
		t.Errorf("the Owner saw %q, sent %v, result %+v", asked, h.lastSent(), out)
	}
	asked = s.Write(t, "instagram_update_profile", map[string]any{"name": "New name"}, &out)
	wantText(t, asked, "Name, now:\n> Example Studio", "Name, new:\n> New name")
	form := h.lastSent()
	got := []string{form.Get("first_name"), form.Get("biography"), form.Get("email"), form.Get("username")}
	if want := []string{"New name", "Fake bio", "studio@example.com", "example.studio"}; !slices.Equal(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	s.Refused(t, "instagram_update_profile", nil, tools.CodeInvalidArgument)
}

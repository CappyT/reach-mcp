package twitter

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-twitter/posts"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/CappyT/reach-mcp/internal/webimage"
)

// tokenRefill gives the throttle bucket of an Account all its tokens back.
const tokenRefill = time.Minute

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("the Owner saw %q, without %q", text, p)
		}
	}
}

var (
	created  = twittertest.Data("create_tweet.tweet_results.rest_id", "500")
	jpegData = "\xff\xd8\xff\xe0 a picture"
)

func fakePictures(_ context.Context, u string) (*webimage.Image, error) {
	switch {
	case strings.HasSuffix(u, "none.jpg"):
		return nil, tools.Invalid("no such image")
	case strings.HasSuffix(u, "large.jpg"):
		return &webimage.Image{JPEG: make([]byte, posts.MaxImageBytes+1), Width: 9000, Height: 9000}, nil
	}
	return &webimage.Image{JPEG: []byte(jpegData), Width: 40, Height: 50}, nil
}

func TestCreatePost(t *testing.T) {
	h, s := writeHarness(t)
	h.a.fetchImage = fakePictures
	h.fake.On(pCreate, created)
	h.fake.On("INIT", reply{Body: `{"media_id_string":"77"}`})
	h.fake.On("APPEND", reply{Status: 204})
	h.fake.On("FINALIZE", reply{Body: `{"media_id_string":"77"}`})

	var out Written
	asked := s.Write(t, "x_create_post", map[string]any{"text": "Hello\nall"}, &out)
	if asked != "x/brand: new post\n\nText:\nHello\nall" {
		t.Errorf("the Owner saw %q", asked)
	}
	if v := h.last().Variables; v["tweet_text"] != "Hello\nall" || v["reply"] != nil || v["attachment_url"] != nil || out != (Written{ID: "500", URL: "https://x.com/i/status/500"}) {
		t.Errorf("sent %v, result %+v", v, out)
	}

	asked = s.Write(t, "x_create_post", map[string]any{"text": "Yes", "reply_to": "https://x.com/bob/status/200", "image_urls": []string{"https://example.com/1.jpg"}}, &out)
	wantText(t, asked, "in reply to https://x.com/bob/status/200 by @bob (\"Bob\")\n> Hello boiler", "1 picture(s)\n\"https://example.com/1.jpg\" (40x50)", "Text:\nYes")
	v := h.last().Variables
	if r, _ := v["reply"].(map[string]any); r["in_reply_to_tweet_id"] != "200" {
		t.Errorf("reply = %v", v["reply"])
	}
	media, _ := v["media"].(map[string]any)
	if list, _ := media["media_entities"].([]any); len(list) != 1 || list[0].(map[string]any)["media_id"] != "77" {
		t.Errorf("media = %v", media)
	}

	asked = s.Write(t, "x_create_post", map[string]any{"text": "Look", "quote": "200"}, &out)
	wantText(t, asked, "that quotes https://x.com/bob/status/200 by @bob (\"Bob\")\n> Hello boiler")
	if got := h.last().Variables["attachment_url"]; got != "https://x.com/i/status/200" {
		t.Errorf("quote = %v", got)
	}
}

func TestCreatePostRefusals(t *testing.T) {
	h, s := writeHarness(t)
	h.a.fetchImage = fakePictures
	for name, tc := range map[string]struct {
		args map[string]any
		text string
	}{
		"empty":          {map[string]any{"text": " "}, "give text, image_urls, or both"},
		"bad reply":      {map[string]any{"text": "a", "reply_to": "bob"}, "reply_to is not a post id"},
		"bad quote":      {map[string]any{"text": "a", "quote": "bob"}, "quote is not a post id"},
		"no picture":     {map[string]any{"image_urls": []string{"https://example.com/none.jpg"}}, "no such image"},
		"large picture":  {map[string]any{"image_urls": []string{"https://example.com/large.jpg"}}, "at most 5242880"},
		"five pictures":  {map[string]any{"image_urls": []string{"a", "b", "c", "d", "e"}}, ""},
		"unknown option": {map[string]any{"text": "a", "poll": "b"}, ""},
	} {
		if text := s.Refused(t, "x_create_post", tc.args, tools.CodeInvalidArgument); !strings.Contains(text, tc.text) {
			t.Errorf("%s: error = %q", name, text)
		}
	}
	h.fake.On(pPost, post(m{}))
	s.Refused(t, "x_create_post", map[string]any{"text": "a", "reply_to": "200"}, tools.CodeNotFound)
}

func TestLongPost(t *testing.T) {
	h, s := writeHarness(t)
	args := map[string]any{"text": strings.Repeat("a", 281)}
	h.fake.On(pCreateLong, twittertest.Data("notetweet_create.tweet_results.rest_id", "501"))
	var out Written
	wantText(t, s.Write(t, "x_create_post", args, &out), "long post: 281 characters as X counts them, above 280 characters X wants Premium", args["text"].(string))
	if out.ID != "501" {
		t.Errorf("result = %+v", out)
	}
	h.fake.On(pCreateLong, twittertest.Failure(200, 37, "Not authorized"))
	if text := s.Failed(t, "x_create_post", args, tools.CodeUnavailable); !strings.Contains(text, "281 characters") || !strings.Contains(text, "Premium") {
		t.Errorf("error = %q", text)
	}
	h.fake.On(pCreateLong, twittertest.Failure(200, 186, "Tweet needs to be a bit shorter"))
	if text := s.Failed(t, "x_create_post", args, tools.CodeUpstream); !strings.Contains(text, "Premium") {
		t.Errorf("error = %q", text)
	}
}

func TestRepost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pRepost, twittertest.Data("create_retweet.retweet_results.rest_id", "600"))
	var out Written
	asked := s.Write(t, "x_repost", map[string]any{"post": "https://x.com/bob/status/200"}, &out)
	wantText(t, asked, "x/brand: repost https://x.com/bob/status/200 by @bob (\"Bob\")\n> Hello boiler")
	if got := h.last().Variables["tweetId"]; got != "200" || out.ID != "200" {
		t.Errorf("reposted %v, result %+v", got, out)
	}
	h.fake.On(pPost, post(twittertest.Post("200", bob, "Hello", m{"perspective": m{"retweeted": true}})))
	s.Refused(t, "x_repost", map[string]any{"post": "200"}, tools.CodeInvalidArgument)
}

func TestDeletePost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pDelete, twittertest.Data("delete_tweet.tweet_results", m{}))
	if text := s.Refused(t, "x_delete_post", map[string]any{"post": "200"}, tools.CodeInvalidArgument); !strings.Contains(text, "belongs to @bob (\"Bob\")") {
		t.Errorf("error = %q", text)
	}
	h.fake.On(pPost, post(adaPost))
	var out Written
	asked := s.Write(t, "x_delete_post", map[string]any{"post": "100"}, &out)
	wantText(t, asked, "x/brand: delete the post https://x.com/ada/status/100 by @ada (\"Ada\")\n> Hello steam")
	if got := h.last().Variables["tweetId"]; got != "100" || out.ID != "100" {
		t.Errorf("deleted %v, result %+v", got, out)
	}
	h.fake.On(pPost, post(twittertest.Post("102", ada, "RT", m{"legacy": m{"retweeted_status_results": bobPost}})))
	asked = s.Write(t, "x_delete_post", map[string]any{"post": "102"}, &out)
	wantText(t, asked, "status/102, a repost by @ada (\"Ada\") of https://x.com/bob/status/200 by @bob (\"Bob\")")
}

func TestUpdateProfile(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.On(pProfile, profile(ada))
	h.fake.On(pEditProfile, reply{Body: `{"id_str":"1","name":"Ada","screen_name":"ada","description":"Engines"}`})
	var out updateProfileOut
	asked := s.Write(t, "x_update_profile", map[string]any{"bio": "Engines"}, &out)
	wantText(t, asked, "edit the profile https://x.com/ada", "Bio, now:\n> Maths", "Bio, new:\n> Engines")
	if f := h.last().Form; strings.Contains(asked, "Name, ") || f.Get("description") != "Engines" || f.Has("name") || out != (updateProfileOut{Name: "Ada", Bio: "Engines"}) {
		t.Errorf("the Owner saw %q, sent %v, result %+v", asked, f, out)
	}
	asked = s.Write(t, "x_update_profile", map[string]any{"name": "Ada L", "bio": ""}, &out)
	wantText(t, asked, "Name, now:\n> Ada", "Name, new:\n> Ada L", "Bio, new:\n(empty)")
	if f := h.last().Form; f.Get("name") != "Ada L" || !f.Has("description") {
		t.Errorf("sent %v", f)
	}
	for _, args := range []map[string]any{
		nil, {"name": ""}, {"name": strings.Repeat("a", 51)}, {"bio": strings.Repeat("a", 161)},
	} {
		s.Refused(t, "x_update_profile", args, tools.CodeInvalidArgument)
	}
}

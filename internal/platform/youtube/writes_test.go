package youtube

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	videoLink = "https://www.youtube.com/watch?v=" + testVideo
	asAda     = "\nas the channel \"Ada\" (@ada)\n"
	longText  = "First line\nSecond line with \"quotes\""
)

func writeHarness(t *testing.T) (*harness, *servertest.Session) {
	t.Helper()
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPlayer, player(ownChannel))
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
}

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range append(parts, "youtube/brand: ") {
		if !strings.Contains(text, p) {
			t.Errorf("the Owner saw %q, without %q", text, p)
		}
	}
}

func TestCreateComment(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pNext, commentSection(comment{id: "c1", text: "Which boiler?\nThanks"}))
	h.fake.on(pCreate, written("c9"))
	h.fake.on(pReply, written("c1.r9"))
	var out Written
	asked := s.Write(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": longText}, &out)
	wantText(t, asked, `comment on the video "Steam" of "Ada"`, videoLink, asAda, "Comment:\n"+longText)
	if r := h.last(); r.op != pCreate || r.body["commentText"] != longText || r.body["createCommentParams"] != "P-CREATE" || !strings.Contains(r.cookie, testSID) {
		t.Errorf("sent %+v", r)
	}
	if out != (Written{ID: "c9", URL: videoLink + "&lc=c9"}) {
		t.Errorf("result = %+v", out)
	}

	asked = s.Write(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": "The red one", "reply_to": "c1"}, &out)
	wantText(t, asked, `reply to the comment of "@bob" on the video "Steam" of "Ada"`, videoLink+"&lc=c1\n", asAda, "> Which boiler?\n> Thanks", "Reply:\nThe red one")
	if r := h.last(); r.op != pReply || r.body["createReplyParams"] != "P-REPLY" || out.ID != "c1.r9" {
		t.Errorf("sent %+v, result %+v", r, out)
	}

	s.Refused(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": " "}, tools.CodeInvalidArgument)
	s.Refused(t, "youtube_create_comment", map[string]any{"video": "x", "text": "Hi"}, tools.CodeInvalidArgument)
	s.Refused(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": "Hi", "reply_to": "c7"}, tools.CodeNotFound)
	h.markDead(t)
	s.Refused(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": "Hi"}, tools.CodeNeedsImport)
}

func TestEditAndDeleteAnOwnComment(t *testing.T) {
	h, s := writeHarness(t)
	old := strings.Repeat("old text ", 60)
	h.fake.on(pNext, commentSection(comment{id: "c1", text: old, own: true}))
	h.fake.on(pEdit, written("c1"))
	h.fake.on(pDelete, written("c1"))
	var out Written
	asked := s.Write(t, "youtube_edit_comment", map[string]any{"video": testVideo, "comment_id": "c1", "text": longText}, &out)
	wantText(t, asked, "edit the comment "+videoLink+"&lc=c1", asAda, "Comment, now:\n> "+old, "Comment, new:\n"+tools.Quote(longText, 0))
	if r := h.last(); r.op != pEdit || r.body["commentText"] != longText || out.ID != "c1" {
		t.Errorf("sent %+v, result %+v", r, out)
	}
	asked = s.Write(t, "youtube_delete_comment", map[string]any{"video": testVideo, "comment_id": "c1"}, &out)
	wantText(t, asked, "delete the comment "+videoLink+"&lc=c1", asAda, "Comment:\n"+old)
	if r := h.last(); r.op != pDelete {
		t.Errorf("sent %+v", r)
	}

	h.fake.on(pNext, commentSection(comment{id: "c1", text: "Not mine"}))
	s.Refused(t, "youtube_edit_comment", map[string]any{"video": testVideo, "comment_id": "c1", "text": "x"}, tools.CodeInvalidArgument)
	s.Refused(t, "youtube_delete_comment", map[string]any{"video": testVideo, "comment_id": "c1"}, tools.CodeInvalidArgument)
}

func TestCreatePost(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on("browse "+ownChannel, in(`"contents":{"createBackstagePostParams":"P-POST"}`))
	h.fake.on(pPost, in(`"actions":[{"backstagePostRenderer":{"postId":"Ugk1"}}]`))
	var out Written
	asked := s.Write(t, "youtube_create_post", map[string]any{"text": longText}, &out)
	wantText(t, asked, "new community post on the channel \"Ada\" (@ada)\nhttps://www.youtube.com/channel/"+ownChannel, "Post:\n"+longText)
	if r := h.last(); r.op != pPost || r.body["commentText"] != longText || out != (Written{ID: "Ugk1", URL: "https://www.youtube.com/post/Ugk1"}) {
		t.Errorf("sent %+v, result %+v", r, out)
	}
	s.Refused(t, "youtube_create_post", map[string]any{"text": ""}, tools.CodeInvalidArgument)
	h.fake.on("browse "+ownChannel, in(`"contents":{"x":1}`))
	s.Failed(t, "youtube_create_post", map[string]any{"text": "Hi"}, tools.CodeUnavailable)
}

func TestFailedWrite(t *testing.T) {
	const (
		unknown = "the result of the write is unknown: it may have happened. Do not send it again before you check"
		nothing = "youtube call failed before the write: nothing changed"
	)
	for name, tc := range map[string]struct {
		op     string
		answer reply
		code   string
		text   string
	}{
		"no answer":             {pCreate, reply{err: errors.New("connection reset")}, tools.CodeUpstream, unknown},
		"deadline":              {pCreate, reply{err: context.DeadlineExceeded}, tools.CodeUpstream, unknown},
		"HTTP 500":              {pCreate, reply{status: 500}, tools.CodeUpstream, unknown},
		"quota in an HTTP 500":  {pCreate, reply{status: 500, body: `{"error":{"status":"RESOURCE_EXHAUSTED"}}`}, tools.CodeUpstream, unknown},
		"200 without a result":  {pCreate, in(`"x":1`), tools.CodeUpstream, unknown},
		"refusal":               {pCreate, in(`"actionResult":{"status":"STATUS_FAILED"},"feedbackText":{"simpleText":"Too many comments"}`), tools.CodeUnavailable, "youtube refused: Too many comments"},
		"unknown status":        {pCreate, in(`"actionResult":{"status":"STATUS_PENDING"}`), tools.CodeUpstream, unknown},
		"unknown comments":      {pNext, in(`"newSection":{}`), tools.CodeUpstream, nothing},
		"429":                   {pCreate, tooMany, tools.CodeRateLimited, "retry after"},
		"signed out":            {pCreate, signedOut, tools.CodeNeedsImport, "needs a new cookie import"},
		"lost before the write": {pNext, reply{err: errors.New("connection reset")}, tools.CodeUpstream, nothing},
		"late before the write": {pNext, reply{err: context.DeadlineExceeded}, tools.CodeUpstream, nothing},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(pNext, commentSection(comment{id: "c1", text: "x"}))
			h.fake.on(tc.op, tc.answer)
			text := s.Failed(t, "youtube_create_comment", map[string]any{"video": testVideo, "text": "Hi"}, tc.code)
			if !strings.Contains(text, tc.text) {
				t.Errorf("error = %q, want %q in it", text, tc.text)
			}
			writes := 0
			for _, r := range h.fake.sent() {
				if r.op == pCreate {
					writes++
				}
			}
			if want := map[bool]int{true: 1, false: 0}[tc.op == pCreate]; writes != want {
				t.Errorf("%d writes, want %d", writes, want)
			}
		})
	}
}

func TestWriteToolsNeedAnAccountOfTheOwner(t *testing.T) {
	h := newHarness(t)
	s := servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
	s.Refused(t, "youtube_create_post", map[string]any{"text": "Hi"}, tools.CodeNeedsImport)
}

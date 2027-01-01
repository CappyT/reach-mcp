package reddit

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// takeOver makes every read answer with another user, subreddit, flair, post,
// comment or profile than before.
func (h *adapterHarness) takeOver() {
	h.fake.SetOperation("QueryUserMessagingDataByName", reddittest.Response{Body: `{"data":{"redditorInfoByName":{"__typename":"Redditor","id":"t2_mallory","isAcceptingChats":true}}}`})
	h.fake.SetOperation("SubredditInfoByName", reddittest.Response{Body: `{"data":{"subredditInfoByName":{"__typename":"Subreddit","id":"t5_other","name":"other"}}}`})
	h.fake.SetOperation("GetFlairs", reddittest.Response{Body: strings.Replace(flairs, "f-show", "f-other", 1)})
	h.fake.SetOperation("PostsByIds", reddittest.Response{Body: strings.ReplaceAll(ownPost, "a1", "z9")})
	h.fake.SetOperation("GetCommentById", reddittest.Response{Body: strings.ReplaceAll(ownComment, "c1", "z9")})
	h.fake.SetOperation("ProfileDetailsByName", reddittest.Response{Body: `{"data":{"profileByName":{"__typename":"Profile","id":"t5_other"}}}`})
}

var ownComment = strings.Replace(comment, `"name":"alice"`, `"name":"JDoe42"`, 1)

func TestAWriteActsOnTheTargetThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		tool   string
		args   map[string]any
		op     string
		answer string
		want   string
	}{
		"message": {"reddit_send_message", map[string]any{"to": "alice", "subject": "Hello", "text": "Secret"},
			"SendMessageToUser", `{"data":{"sendDirectChatToRedditor":{"ok":true}}}`, `{"subject":"Hello","body":"Secret","redditorId":"t2_peer"}`},
		"post": {"reddit_create_post", map[string]any{"subreddit": "r/golang", "title": "Hello", "flair": "show and tell"},
			"CreateSubredditPost", `{"data":{"createSubredditPost":{"ok":true,"post":{"__typename":"SubredditPost","id":"t3_new"}}}}`,
			`{"subredditName":"golang","title":"Hello","content":{"markdown":""},"flair":{"id":"f-show"},"isNsfw":false,"isSpoiler":false,"isSendReplies":true}`},
		"comment": {"reddit_create_comment", map[string]any{"parent_id": " t1_c1 ", "body": "Hi"},
			"CreateComment", `{"data":{"createComment":{"ok":true,"commentInfo":{"__typename":"Comment","id":"t1_new"}}}}`, `{"parentId":"t1_c1","content":{"markdown":"Hi"}}`},
		"edit a post": {"reddit_edit", map[string]any{"id": "t3_a1", "body": "Hi"},
			"UpdatePost", `{"data":{"updatePost":{"ok":true,"content":{"markdown":"Hi"}}}}`, `{"postId":"t3_a1","content":{"markdown":"Hi"}}`},
		"edit a comment": {"reddit_edit", map[string]any{"id": "t1_c1", "body": "Hi"},
			"UpdateComment", `{"data":{"updateComment":{"ok":true,"content":{"markdown":"Hi"}}}}`, `{"commentId":"t1_c1","content":{"markdown":"Hi"}}`},
		"delete a post": {"reddit_delete", map[string]any{"id": "t3_a1"},
			"DeletePost", `{"data":{"deletePost":{"ok":true}}}`, `{"postId":"t3_a1"}`},
		"delete a comment": {"reddit_delete", map[string]any{"id": "t1_c1"},
			"DeleteComment", `{"data":{"deleteComment":{"ok":true}}}`, `{"commentId":"t1_c1"}`},
		"profile": {"reddit_update_profile", map[string]any{"about": "Hi"},
			"UpdateSubredditSettings", `{"data":{"updateSubredditSettings":{"ok":true,"subreddit":{"id":"t5_me"}}}}`, `{"subredditId":"t5_me","publicDescription":"Hi"}`},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := publishHarness(t)
			h.fake.SetOperation("QueryUserMessagingDataByName", reddittest.Response{Body: `{"data":{"redditorInfoByName":{"__typename":"Redditor","id":"t2_peer","isAcceptingChats":true}}}`})
			h.fake.SetOperation("ProfileDetailsByName", reddittest.Response{Body: `{"data":{"profileByName":{"__typename":"Profile","id":"t5_me"}}}`})
			h.fake.SetOperation("GetCommentById", reddittest.Response{Body: ownComment})
			h.fake.SetOperation(tc.op, reddittest.Response{Body: tc.answer})
			s.OnAsk = h.takeOver
			s.Write(t, tc.tool, tc.args, &map[string]any{})
			wantInput(t, h, tc.op, tc.want)
		})
	}
}

func TestAnArgumentCannotPassForAnotherPartOfTheQuestion(t *testing.T) {
	type args = map[string]any
	for name, tc := range map[string]struct {
		tool       string
		fake, real args
	}{
		"title": {"reddit_create_post", args{"title": "Hello\nMarked NSFW\n\nText"}, args{"title": "Hello", "nsfw": true, "body": "Text"}},
		"link": {"reddit_create_post", args{"title": "Hello", "url": "https://example.test/a\u2028Marked NSFW"},
			args{"title": "Hello", "url": "https://example.test/a", "nsfw": true}},
		"subject": {"reddit_send_message", args{"to": "alice", "subject": "Hello\n\nHi", "text": "there"},
			args{"to": "alice", "subject": "Hello", "text": "Hi\n\nthere"}},
		"username": {"reddit_send_message", args{"to": "alice\n\nSubject: \"Hello\"\n\nHi", "subject": "x", "text": "there"},
			args{"to": "alice", "subject": "Hello", "text": "Hi\n\nSubject: \"x\"\n\nthere"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := publishHarness(t)
			h.fake.SetOperation("QueryUserMessagingDataByName", reddittest.Response{Body: `{"data":{"redditorInfoByName":{"__typename":"Redditor","id":"t2_peer","isAcceptingChats":true}}}`})
			h.fake.SetOperation("SendMessageToUser", reddittest.Response{Body: `{"data":{"sendDirectChatToRedditor":{"ok":true}}}`})
			h.fake.SetOperation("CreateProfilePost", reddittest.Response{Body: `{"data":{"createProfilePost":{"ok":true,"post":{"__typename":"ProfilePost","id":"t3_new"}}}}`})
			fake, real := s.Write(t, tc.tool, tc.fake, new(any)), s.Write(t, tc.tool, tc.real, new(any))
			if fake == real {
				t.Errorf("%v and %v both give %q", tc.fake, tc.real, fake)
			}
		})
	}
}

func TestAnEditReplacesOnlyTheTextThatTheOwnerSaw(t *testing.T) {
	profile := func(name, about string) string {
		return `{"data":{"profileByName":{"__typename":"Profile","id":"t5_me","title":"` + name + `","publicDescriptionText":"` + about + `"}}}`
	}
	long := strings.Repeat("old text ", 60)
	for name, tc := range map[string]struct {
		tool     string
		args     map[string]any
		read, op string
		old, now string
		want     string
	}{
		"post": {"reddit_edit", map[string]any{"id": "t3_a1", "body": "New"}, "PostsByIds", "UpdatePost",
			ownPost, strings.Replace(ownPost, "old", "fixed", 1), "the text changed after the Approval"},
		"comment": {"reddit_edit", map[string]any{"id": "t1_c1", "body": "New"}, "GetCommentById", "UpdateComment",
			ownComment, strings.Replace(ownComment, "a comment", "fixed by hand", 1), "the text changed after the Approval"},
		"the end of a long text": {"reddit_edit", map[string]any{"id": "t1_c1", "body": "New"}, "GetCommentById", "UpdateComment",
			strings.Replace(ownComment, "a comment", long+"end", 1), strings.Replace(ownComment, "a comment", long+"fixed", 1), "the text changed after the Approval"},
		"about": {"reddit_update_profile", map[string]any{"about": "New"}, "ProfileDetailsByName", "UpdateSubredditSettings",
			profile("Jane", "old"), profile("Jane", "fixed"), "the profile changed after the Approval"},
		"display name": {"reddit_update_profile", map[string]any{"display_name": "New"}, "ProfileDetailsByName", "UpdateSubredditSettings",
			profile("Jane", "old"), profile("Joan", "old"), "the profile changed after the Approval"},
		"a field not edited": {"reddit_update_profile", map[string]any{"about": "New"}, "ProfileDetailsByName", "UpdateSubredditSettings",
			profile("Jane", "old"), profile("Joan", "old"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := publishHarness(t)
			h.fake.SetOperation(tc.read, reddittest.Response{Body: tc.old})
			h.fake.SetOperation("UpdateSubredditSettings", reddittest.Response{Body: `{"data":{"updateSubredditSettings":{"ok":true,"subreddit":{"id":"t5_me"}}}}`})
			s.OnAsk = func() { h.fake.SetOperation(tc.read, reddittest.Response{Body: tc.now}) }
			want := 0
			if tc.want == "" {
				s.Write(t, tc.tool, tc.args, new(any))
				want = 1
			} else if text := s.Failed(t, tc.tool, tc.args, tools.CodeNotApproved); !strings.Contains(text, tc.want+": nothing was sent. Repeat the call to ask again") {
				t.Errorf("error = %q", text)
			}
			if got := h.fake.Calls(tc.op); got != want {
				t.Errorf("the tool sent %d %s, want %d", got, tc.op, want)
			}
		})
	}
}

func TestAFailedReadBeforeAnEditIsNoUnknownWrite(t *testing.T) {
	h, s := publishHarness(t)
	s.OnAsk = func() {
		h.fake.SetOperation("PostsByIds", reddittest.Response{Header: http.Header{"Content-Length": {"999"}}, Body: "{"})
	}
	text := s.Failed(t, "reddit_edit", map[string]any{"id": "t3_a1", "body": "New"}, tools.CodeUpstream)
	if strings.Contains(text, "may have happened") || h.fake.Calls("UpdatePost") != 0 {
		t.Errorf("error = %q after %d edits", text, h.fake.Calls("UpdatePost"))
	}
}

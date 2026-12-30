package reddit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	ownPost = `{"data":{"postsInfoByIds":[{"__typename":"SubredditPost","id":"t3_a1","postTitle":"My post","isSelfPost":true,
		"permalink":"/r/golang/comments/a1/my_post/","content":{"markdown":"old\ntext"},"authorInfo":{"__typename":"Redditor","name":"JDoe42"},
		"subreddit":{"__typename":"Subreddit","id":"t5_2rc7j","name":"golang"}}]}}`
	comment = `{"data":{"commentById":{"__typename":"Comment","id":"t1_c1","permalink":"/r/golang/comments/a1/my_post/c1/",
		"content":{"markdown":"a comment"},"authorInfo":{"__typename":"Redditor","name":"alice"},
		"postInfo":{"__typename":"SubredditPost","id":"t3_a1","postTitle":"My post","subreddit":{"__typename":"Subreddit","name":"golang"}}}}}`
	flairs = `{"data":{"subredditInfoByName":{"__typename":"Subreddit","postFlairTemplates":[
		{"__typename":"FlairTemplate","id":"f-mod","text":"Announcement","isModOnly":true},
		{"__typename":"FlairTemplate","id":"f-show","text":"Show and tell"}]}}}`
)

func publishHarness(t *testing.T) (*adapterHarness, *servertest.Session) {
	t.Helper()
	h := newAdapterHarness(t, 50)
	h.importJDoe42(t)
	h.fake.SetOperation("SubredditInfoByName", testdataResponse(t, "subreddit/golang.json"))
	h.fake.SetOperation("PostsByIds", reddittest.Response{Body: ownPost})
	h.fake.SetOperation("GetCommentById", reddittest.Response{Body: comment})
	h.fake.SetOperation("GetFlairs", reddittest.Response{Body: flairs})
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: "JDoe42"}, h.a.Tools())
}

// wantInput fails the test unless the last call of op sent want as its input.
func wantInput(t *testing.T, h *adapterHarness, op, want string) {
	t.Helper()
	var sent struct {
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(h.fake.LastVariables(op), &sent); err != nil {
		t.Fatalf("variables of %s: %v", op, err)
	}
	var got, exp any
	if err := json.Unmarshal(sent.Input, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &exp); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	e, _ := json.Marshal(exp)
	if string(g) != string(e) {
		t.Errorf("%s sent %s\nwant %s", op, g, e)
	}
}

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("text %q lacks %q", text, p)
		}
	}
}

func TestCreatePostInASubreddit(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("CreateSubredditPost", reddittest.Response{Body: `{"data":{"createSubredditPost":{"ok":true,"post":{"__typename":"SubredditPost","id":"t3_new"}}}}`})
	var out Written
	asked := s.Write(t, "reddit_create_post", map[string]any{
		"subreddit": "r/golang", "title": "Hello", "body": "**Hi**", "flair": "show and tell", "spoiler": true,
	}, &out)
	wantText(t, asked, "reddit/JDoe42: ", "r/golang", "Hello", "**Hi**", "show and tell", "spoiler")
	if out != (Written{ID: "t3_new", URL: "https://www.reddit.com/comments/new"}) {
		t.Errorf("result = %+v", out)
	}
	wantInput(t, h, "CreateSubredditPost", `{"subredditName":"golang","title":"Hello","content":{"markdown":"**Hi**"},
		"flair":{"id":"f-show"},"isNsfw":false,"isSpoiler":true,"isSendReplies":true}`)
}

func TestCreateLinkPostOnTheOwnProfile(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("CreateProfilePost", reddittest.Response{Body: `{"data":{"createProfilePost":{"ok":true,"post":{"__typename":"ProfilePost","id":"t3_new"}}}}`})
	asked := s.Write(t, "reddit_create_post", map[string]any{"title": "Hello", "url": "https://example.test/a"}, new(Written))
	wantText(t, asked, "u/JDoe42", "https://example.test/a")
	wantInput(t, h, "CreateProfilePost", `{"title":"Hello","link":{"url":"https://example.test/a"},"isNsfw":false,"isSpoiler":false,"isSendReplies":true}`)
}

func TestCreatePostRefusesBadArguments(t *testing.T) {
	_, s := publishHarness(t)
	for name, args := range map[string]map[string]any{
		"body and url":           {"title": "a", "body": "b", "url": "https://example.test"},
		"blank title":            {"title": " "},
		"relative url":           {"title": "a", "url": "example.test/a"},
		"unknown flair":          {"title": "a", "subreddit": "golang", "flair": "nope"},
		"moderator flair":        {"title": "a", "subreddit": "golang", "flair": "Announcement"},
		"flair on a profile":     {"title": "a", "flair": "Show and tell"},
		"title over 300":         {"title": strings.Repeat("a", 301)},
		"argument it never had":  {"title": "a", "image": "x"},
		"no title":               {"body": "b"},
		"subreddit of bad shape": {"title": "a", "subreddit": 1},
	} {
		t.Run(name, func(t *testing.T) {
			s.Refused(t, "reddit_create_post", args, tools.CodeInvalidArgument)
		})
	}
}

func TestCreatePostShowsTheReasonOfReddit(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("CreateSubredditPost", reddittest.Response{Body: `{"data":{"createSubredditPost":{"ok":false,"errors":[{"message":"you are doing that too much"}]}}}`})
	text := s.Failed(t, "reddit_create_post", map[string]any{"subreddit": "golang", "title": "Hello"}, tools.CodeUpstream)
	wantText(t, text, "you are doing that too much")
}

func TestCreateComment(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("CreateComment", reddittest.Response{Body: `{"data":{"createComment":{"ok":true,"commentInfo":{"__typename":"Comment","id":"t1_new","permalink":"/r/golang/comments/a1/my_post/new/"}}}}`})
	var out Written
	asked := s.Write(t, "reddit_create_comment", map[string]any{"parent_id": "t1_c1", "body": "I agree"}, &out)
	wantText(t, asked, "u/alice", "r/golang", "My post", "> a comment", "I agree")
	if out != (Written{ID: "t1_new", URL: "https://www.reddit.com/r/golang/comments/a1/my_post/new/"}) {
		t.Errorf("result = %+v", out)
	}
	wantInput(t, h, "CreateComment", `{"parentId":"t1_c1","content":{"markdown":"I agree"}}`)

	s.Refused(t, "reddit_create_comment", map[string]any{"parent_id": "a1", "body": "x"}, tools.CodeInvalidArgument)
	s.Refused(t, "reddit_create_comment", map[string]any{"parent_id": "t3_a1", "body": " "}, tools.CodeInvalidArgument)
}

func TestEditAndDeleteOwnPost(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("UpdatePost", reddittest.Response{Body: `{"data":{"updatePost":{"ok":true,"content":{"markdown":"new"}}}}`})
	h.fake.SetOperation("DeletePost", reddittest.Response{Body: `{"data":{"deletePost":{"ok":true}}}`})
	asked := s.Write(t, "reddit_edit", map[string]any{"id": "t3_a1", "body": "new"}, new(Written))
	wantText(t, asked, `"My post"`, "> old\n> text", "New text:\nnew")
	wantInput(t, h, "UpdatePost", `{"postId":"t3_a1","content":{"markdown":"new"}}`)
	asked = s.Write(t, "reddit_delete", map[string]any{"id": "t3_a1"}, new(Written))
	wantText(t, asked, "delete the post", `"My post"`)
	wantInput(t, h, "DeletePost", `{"postId":"t3_a1"}`)
}

func TestEditAndDeleteRefuseAThingOfAnotherUser(t *testing.T) {
	h, s := publishHarness(t)
	s.Refused(t, "reddit_edit", map[string]any{"id": "t1_c1", "body": "x"}, tools.CodeInvalidArgument)
	s.Refused(t, "reddit_delete", map[string]any{"id": "t1_c1"}, tools.CodeInvalidArgument)
	h.fake.SetOperation("PostsByIds", reddittest.Response{Body: strings.Replace(ownPost, `"isSelfPost":true`, `"isSelfPost":false`, 1)})
	s.Refused(t, "reddit_edit", map[string]any{"id": "t3_a1", "body": "x"}, tools.CodeInvalidArgument)
}

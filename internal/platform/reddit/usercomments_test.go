package reddit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	userCommentsTool = "reddit_get_user_comments"
	userCommentsOp   = "SubmittedComments"
)

func userCommentsHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).userCommentsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(userCommentsOp, testdataResponse(t, "usercomments/page.json"))
	h.fake.SetOperation(hydrateOp, testdataResponse(t, "usercomments/posts.json"))
	h.fake.SetOperation(liveCommentsOp, testdataResponse(t, "usercomments/comments.json"))
	return h
}

func TestUserComments(t *testing.T) {
	h := userCommentsHarness(t)

	var out userCommentsOut
	h.result(t, userCommentsTool, map[string]any{"name": "u/alice"}, &out)

	// c3 is under an NSFW post and c4 under a deleted one.
	want := []UserComment{
		{
			CommentHit: CommentHit{
				ID: "t1_c1", Author: "alice", CreatedAt: "2026-10-01T19:00:00Z", Score: 7,
				Body: "the **full** comment one", PostID: "t3_a1", PostTitle: "First post", Subreddit: "golang",
			},
			Permalink: "/r/golang/comments/a1/first_post/c1/", Views: new(int64(120)),
		},
		{ // LiveCommentsByIds returns this comment as deleted, and its post is on a profile.
			CommentHit: CommentHit{
				ID: "t1_c2", Author: "alice", CreatedAt: "2026-10-01T18:00:00Z", Score: 2,
				Body: "preview two", PostID: "t3_p1", PostTitle: "Profile post",
			},
		},
		{ // LiveCommentsByIds does not return this comment.
			CommentHit: CommentHit{
				ID: "t1_c5", Author: "alice", CreatedAt: "2026-10-01T15:00:00Z", Score: 3,
				Body: "preview five", PostID: "t3_a1", PostTitle: "First post", Subreddit: "golang",
			},
		},
	}
	if !reflect.DeepEqual(out.Comments, want) {
		t.Errorf("comments = %+v\nwant %+v", out.Comments, want)
	}
	if got := sentIDs(t, h, hydrateOp); got != "t3_a1,t3_gone,t3_p1,t3_x1" {
		t.Errorf("posts read = %s, want each post once", got)
	}
}

func TestUserCommentsWithoutViewsAreNull(t *testing.T) {
	h := userCommentsHarness(t)
	text, isErr := h.callTool(t, userCommentsTool, map[string]any{"name": "alice"})
	if isErr || strings.Count(text, `"views":null`) != 2 {
		t.Errorf("result = %s, want null views on two comments", text)
	}
}

func TestUserCommentsIncludeNSFW(t *testing.T) {
	h := userCommentsHarness(t)

	var out userCommentsOut
	h.result(t, userCommentsTool, map[string]any{"name": "alice", "include_nsfw": true}, &out)
	if len(out.Comments) != 5 {
		t.Errorf("%d comments, want all 5", len(out.Comments))
	}
	if n := h.fake.Calls(hydrateOp); n != 0 {
		t.Errorf("%s calls = %d, want 0 with include_nsfw", hydrateOp, n)
	}
}

func TestUserCommentsPageToken(t *testing.T) {
	h := userCommentsHarness(t)
	var first, second userCommentsOut
	h.result(t, userCommentsTool, map[string]any{"name": "alice"}, &first)
	h.result(t, userCommentsTool, map[string]any{"name": "alice", "page_token": first.NextPageToken}, &second)

	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(userCommentsOp), &vars); err != nil || vars["after"] != "cursor-1" || vars["name"] != "alice" {
		t.Errorf("variables = %v (%v), want the cursor of the first page", vars, err)
	}

	calls := h.fake.Requests()
	h.toolError(t, userCommentsTool, map[string]any{"name": "bob", "page_token": first.NextPageToken}, tools.CodeInvalidArgument)
	if got := h.fake.Requests() - calls; got != 0 {
		t.Errorf("a refused call sent %d requests", got)
	}
}

func TestUserCommentsAreUntrusted(t *testing.T) {
	userCommentsHarness(t).wantUntrusted(t, userCommentsTool, map[string]any{"name": "alice"})
}

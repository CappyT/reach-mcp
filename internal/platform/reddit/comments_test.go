package reddit

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

func commentIDs(cs []Comment) []string {
	var ids []string
	for _, c := range cs {
		ids = append(ids, c.ID)
		for _, id := range commentIDs(c.Replies) {
			ids = append(ids, "  "+id)
		}
	}
	return ids
}

func newCommentsHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).postsTool, (*Adapter).commentsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nil))
	h.fake.SetOperation(commentsOp, fixture(t, "testdata/comments/nested.json", nil))
	return h
}

// The tree is returned through the go-sdk client, which proves the
// hand-written output schema accepts the recursive Comment.
func TestGetCommentsAppliesTheDepthLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"depth 1":       {map[string]any{"max_depth": 1}, "t1_a,t1_e"},
		"depth 2":       {map[string]any{"max_depth": 2}, "t1_a,  t1_b,t1_e"},
		"default is 3":  {nil, "t1_a,  t1_b,    t1_c,t1_e"},
		"depth 8":       {map[string]any{"max_depth": 8}, "t1_a,  t1_b,    t1_c,      t1_d,t1_e"},
		"sort accepted": {map[string]any{"sort": "qa", "max_depth": 1}, "t1_a,t1_e"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCommentsHarness(t)
			args := map[string]any{"post_id": "1wa14q6"}
			for k, v := range tc.args {
				args[k] = v
			}
			var out commentsOut
			h.result(t, "reddit_get_comments", args, &out)
			if got := strings.Join(commentIDs(out.Comments), ","); got != tc.want {
				t.Errorf("tree = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestGetCommentsFields(t *testing.T) {
	h := newCommentsHarness(t)
	var out commentsOut
	h.result(t, "reddit_get_comments", map[string]any{"post_id": "t3_1wa14q6", "max_depth": 2}, &out)
	a := out.Comments[0]
	if a.Author != "alice" || a.Score != 10 || a.Depth != 0 || a.Body != "top level" || a.CreatedAt != "2026-09-07T23:35:34Z" {
		t.Errorf("comment a = %+v", a)
	}
	if b := a.Replies[0]; b.Depth != 1 || b.Author != "bob" || len(b.Replies) != 0 {
		t.Errorf("comment b = %+v, want depth 1 and no replies below the limit", b)
	}
	if e := out.Comments[1]; e.Replies == nil || len(e.Replies) != 0 {
		t.Errorf("comment e replies = %#v, want an empty list", e.Replies)
	}
}

func TestGetCommentsCutsTheBody(t *testing.T) {
	h := newCommentsHarness(t)
	h.a.limits.BodyCut = 10
	var out commentsOut
	h.result(t, "reddit_get_comments", map[string]any{"post_id": "1wa14q6", "max_depth": 2}, &out)
	b := out.Comments[0].Replies[0]
	if b.Body != "reply xxxx" || !b.BodyTruncated {
		t.Errorf("body = %q, truncated %v; want the first 10 characters and the flag", b.Body, b.BodyTruncated)
	}
	if out.Comments[0].BodyTruncated {
		t.Error("a short body is flagged as cut")
	}
}

func TestGetCommentsOnNSFWPost(t *testing.T) {
	nsfw := func(doc map[string]any) { firstPost(doc)["isNsfw"] = true }

	t.Run("not_found without include_nsfw", func(t *testing.T) {
		h := newCommentsHarness(t)
		h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nsfw))
		h.toolError(t, "reddit_get_comments", map[string]any{"post_id": "1wa14q6"}, tools.CodeNotFound)
		if got := h.fake.Calls(commentsOp); got != 0 {
			t.Errorf("the comment operation ran %d times for an NSFW post", got)
		}
	})
	t.Run("allowed with include_nsfw", func(t *testing.T) {
		h := newCommentsHarness(t)
		h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nsfw))
		var out commentsOut
		h.result(t, "reddit_get_comments", map[string]any{"post_id": "1wa14q6", "include_nsfw": true}, &out)
		if len(out.Comments) != 2 {
			t.Errorf("got %d top-level comments, want 2", len(out.Comments))
		}
	})
}

func TestGetCommentsRefusals(t *testing.T) {
	h := newCommentsHarness(t)
	for name, args := range map[string]map[string]any{
		"max_depth past the bound": {"post_id": "x", "max_depth": 9},
		"unknown sort":             {"post_id": "x", "sort": "best"},
	} {
		if text, isErr := h.callTool(t, "reddit_get_comments", args); !isErr || !strings.Contains(text, "validating") {
			t.Errorf("%s: %q (IsError %v), want a schema refusal", name, text, isErr)
		}
	}
	h.toolError(t, "reddit_get_comments", map[string]any{"post_id": "t1_abc"}, tools.CodeInvalidArgument)
}

func TestGetCommentsTwoOperationsTakeTwoTokens(t *testing.T) {
	h := newAdapterHarness(t, 2, (*Adapter).commentsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nil))
	h.fake.SetOperation(commentsOp, fixture(t, "testdata/comments/nested.json", nil))

	var out commentsOut
	h.result(t, "reddit_get_comments", map[string]any{"post_id": "1wa14q6"}, &out)
	h.toolError(t, "reddit_get_comments", map[string]any{"post_id": "1wa14q6"}, tools.CodeRateLimited)
}

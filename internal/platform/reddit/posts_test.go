package reddit

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	postsByIDsOp = "PostsByIds"
	commentsOp   = "PostComments"
)

// fixture reads a testdata file and lets edit change its decoded JSON.
func fixture(t *testing.T, path string, edit func(doc map[string]any)) reddittest.Response {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if edit == nil {
		return reddittest.Response{Body: string(raw)}
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return reddittest.Response{Body: string(out)}
}

// firstPost returns the first post of a PostsByIds document.
func firstPost(doc map[string]any) map[string]any {
	return doc["data"].(map[string]any)["postsInfoByIds"].([]any)[0].(map[string]any)
}

func TestGetPostsReturnsTheCompactItem(t *testing.T) {
	h := newAdapterHarness(t, 10, (*Adapter).postsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nil))

	var out postsOut
	h.result(t, "reddit_get_posts", map[string]any{"ids": []string{"1wa14q6"}}, &out)
	if len(out.Posts) != 1 {
		t.Fatalf("got %d posts, want 1", len(out.Posts))
	}
	p := out.Posts[0]
	if p.ID != "t3_1wa14q6" || p.Title != "Small Projects" || p.Author != "AutoModerator" || p.Subreddit != "golang" {
		t.Errorf("post = %+v", p)
	}
	if p.CreatedAt != "2026-09-07T19:01:38Z" || p.Score != 21 || p.NumComments != 11 || p.NSFW {
		t.Errorf("post counts = %+v", p)
	}
	if p.Permalink != "/r/golang/comments/1wa14q6/small_projects/" || p.URL == "" {
		t.Errorf("post links = %q, %q", p.Permalink, p.URL)
	}
	if !strings.HasPrefix(p.Body, "This is the weekly thread") || p.BodyTruncated {
		t.Errorf("body = %q, truncated %v", p.Body, p.BodyTruncated)
	}
}

func TestGetPostsCutsTheBody(t *testing.T) {
	h := newAdapterHarness(t, 10, (*Adapter).postsTool)
	h.a.limits.BodyCut = 20
	h.importJDoe42(t)
	h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nil))

	var out postsOut
	h.result(t, "reddit_get_posts", map[string]any{"ids": []string{"t3_1wa14q6"}}, &out)
	p := out.Posts[0]
	if p.Body != "This is the weekly t" || !p.BodyTruncated {
		t.Errorf("body = %q, truncated %v; want the first 20 characters and the flag", p.Body, p.BodyTruncated)
	}
}

func TestGetPostsDropsNSFWAndUnavailable(t *testing.T) {
	nsfwAndGone := func(doc map[string]any) {
		list := doc["data"].(map[string]any)
		first := firstPost(doc)
		nsfw := map[string]any{}
		for k, v := range first {
			nsfw[k] = v
		}
		nsfw["id"], nsfw["isNsfw"] = "t3_nsfw", true
		gone := map[string]any{"__typename": "DeletedPost", "id": "t3_gone"}
		list["postsInfoByIds"] = []any{first, nsfw, gone}
	}
	for name, tc := range map[string]struct {
		args map[string]any
		want []string
	}{
		"default":      {map[string]any{"ids": []string{"a", "b", "c"}}, []string{"t3_1wa14q6"}},
		"include_nsfw": {map[string]any{"ids": []string{"a", "b", "c"}, "include_nsfw": true}, []string{"t3_1wa14q6", "t3_nsfw"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAdapterHarness(t, 10, (*Adapter).postsTool)
			h.importJDoe42(t)
			h.fake.SetOperation(postsByIDsOp, fixture(t, "testdata/posts/by_ids.json", nsfwAndGone))
			var out postsOut
			h.result(t, "reddit_get_posts", tc.args, &out)
			var got []string
			for _, p := range out.Posts {
				got = append(got, p.ID)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("ids = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestGetPostsRefusesBadIDs(t *testing.T) {
	h := newAdapterHarness(t, 10, (*Adapter).postsTool)
	h.importJDoe42(t)
	calls := h.fake.Calls(postsByIDsOp)

	tooMany := make([]string, 26)
	for i := range tooMany {
		tooMany[i] = "abc"
	}
	for name, ids := range map[string][]string{"empty": {}, "too many": tooMany} {
		text, isErr := h.callTool(t, "reddit_get_posts", map[string]any{"ids": ids})
		if !isErr || !strings.Contains(text, "validating") {
			t.Errorf("%s: %q (IsError %v), want a schema refusal", name, text, isErr)
		}
	}
	h.toolError(t, "reddit_get_posts", map[string]any{"ids": []string{"t1_comment"}}, tools.CodeInvalidArgument)
	if got := h.fake.Calls(postsByIDsOp) - calls; got != 0 {
		t.Errorf("refused calls sent %d requests", got)
	}
}

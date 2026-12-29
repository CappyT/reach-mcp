package instagram

import (
	"strings"
	"testing"
)

const wantProfile = `{
	"untrusted": true, "id": "9001", "username": "example.studio", "url": "https://www.instagram.com/example.studio/",
	"name": "Example Studio", "bio": "Fake bio", "links": [{"title": "Shop", "url": "https://example.com/shop"}],
	"category": "Design studio", "account_type": "business", "verified": true, "followers": 120, "following": 0, "posts": 31,
	"followed_by_account": true, "follows_account": false
}`

func TestProfileByEachReference(t *testing.T) {
	for ref, path := range map[string]string{
		"":                pByID,
		ownID:             pByID,
		"example.studio":  pByName,
		"@Example.Studio": pByName,
		"https://www.instagram.com/example.studio/?hl=en": pByName,
	} {
		t.Run(ref, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(path, fixture(t, "profile.json"))
			args := map[string]any{}
			if ref != "" {
				args["user"] = ref
			}
			h.wantJSON(t, "instagram_get_profile", args, wantProfile)
		})
	}
}

func TestProfileWithoutARelation(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pByID, fixture(t, "profile.json", `"friendship_status": {"following": true, "followed_by": false}`, `"friendship_status": null`))
	text, _ := h.callTool(t, "instagram_get_profile", nil)
	if strings.Contains(text, "follows_account") || strings.Contains(text, "followed_by_account") {
		t.Errorf("profile = %s", text)
	}
}

func TestUserReferenceIsChecked(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for _, ref := range []string{"two words", "a/b", strings.Repeat("a", 31), "https://example.com/example.studio", "https://www.instagram.com/p/AAAAAAAAAPo/", "@"} {
		h.refusedUnsent(t, "instagram_get_profile", map[string]any{"user": ref})
		h.refusedUnsent(t, userPostsTool, map[string]any{"user": ref})
	}
	h.fake.on(pByName, notFound)
	h.toolError(t, "instagram_get_profile", map[string]any{"user": "example.studio"}, "not_found: ")
}

func TestUserPosts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pByName, fixture(t, "profile.json"))
	h.fake.on(pPosts, fixture(t, "user_posts.json"), fixture(t, "user_posts.json", `"more_available": true`, `"more_available": false`))
	var page userPostsOut
	if n := h.sentBy(func() { h.result(t, userPostsTool, map[string]any{"user": "example.studio"}, &page) }); n != 2 {
		t.Errorf("the first page sent %d requests, want the user and the posts", n)
	}
	if q := h.lastSent(); q.Get("count") != "12" || q.Has("max_id") {
		t.Errorf("query = %v", q)
	}
	token := page.NextPageToken
	page.NextPageToken = ""
	if len(page.Posts) != 3 || !page.Untrusted || token == "" {
		t.Fatalf("page = %+v", page)
	}

	if n := h.sentBy(func() {
		h.result(t, userPostsTool, map[string]any{"user": "@Example.Studio", "page_token": token}, &page)
	}); n != 1 {
		t.Errorf("the next page sent %d requests, want 1", n)
	}
	if q := h.lastSent(); q.Get("max_id") != "cursor-2" {
		t.Errorf("query = %v", q)
	}
	if page.NextPageToken != "" {
		t.Error("the last page has a token")
	}
}

func TestPostItems(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPosts, fixture(t, "user_posts.json", `"more_available": true`, `"more_available": false`))
	h.wantJSON(t, userPostsTool, nil, `{"untrusted": true, "posts": [
		{"id": "1000", "url": "https://www.instagram.com/reel/AAAAAAAAAPo/", "author": {"username": "example.studio", "name": "Example Studio"},
		 "kind": "reel", "text": "Fake reel", "published_at": "2026-09-21T14:13:20Z", "likes": 5, "comments": 3, "reposts": 2, "views": 90,
		 "duration_seconds": 13, "liked": true},
		{"id": "1001", "url": "https://www.instagram.com/p/AAAAAAAAAPp/", "author": {"username": "example.studio"}, "kind": "carousel",
		 "published_at": "2026-09-21T14:13:20Z", "likes": 0, "comments": 0, "reposts": 0, "items": 2, "location": "Fake place",
		 "coauthors": ["fake.partner"], "tagged": ["fake.friend"]},
		{"id": "1002", "url": "https://www.instagram.com/p/AAAAAAAAAPq/", "author": {"username": "example.studio"}, "kind": "video",
		 "published_at": "2026-09-21T14:13:20Z", "comments": 1, "reposts": 0, "counts_hidden": true, "duration_seconds": 3}
	]}`)
}

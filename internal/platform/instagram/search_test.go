package instagram

import "testing"

func TestSearchAccounts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pAccounts, fixture(t, "search_accounts.json"), fixture(t, "search_accounts.json", `"has_more": true`, `"has_more": false`))
	args := map[string]any{"query": "fake", "type": "accounts"}
	var page searchOut
	h.result(t, searchTool, args, &page)
	args["page_token"] = page.NextPageToken
	h.wantJSON(t, searchTool, args, `{"untrusted": true, "accounts": [
		{"id": "9001", "username": "example.studio", "name": "Example Studio", "url": "https://www.instagram.com/example.studio/", "verified": true, "followers": 120},
		{"id": "44", "username": "fake.friend", "url": "https://www.instagram.com/fake.friend/", "private": true}
	]}`)
	if q := h.lastSent(); q.Get("query") != "fake" || q.Get("rank_token") != "rank-1" || q.Get("page_token") != "page-2" {
		t.Errorf("query = %v", q)
	}
	h.refusedUnsent(t, searchTool, map[string]any{"query": " ", "type": "accounts"})
}

func TestSearchHashtags(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pHashtags, fixture(t, "hashtags.json"))
	h.wantJSON(t, searchTool, map[string]any{"query": "#fake", "type": "hashtags"}, `{"untrusted": true, "hashtags": [
		{"name": "fakedesign", "url": "https://www.instagram.com/explore/tags/fakedesign/", "posts": 1200},
		{"name": "fake\u00e9", "url": "https://www.instagram.com/explore/tags/fake%C3%A9/", "posts": 0}
	]}`)
	if q := h.lastSent(); q.Get("q") != "fake" {
		t.Errorf("query = %v", q)
	}
	h.refusedUnsent(t, searchTool, map[string]any{"query": "#", "type": "hashtags"})
}

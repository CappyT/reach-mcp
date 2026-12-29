package instagram

import "testing"

func TestCommentsPaging(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pComments, fixture(t, "comments.json"),
		fixture(t, "comments.json", `"has_more_headload_comments": true`, `"has_more_headload_comments": false`),
		fixture(t, "comments.json", `"has_more_headload_comments": true`, `"has_more_headload_comments": false`, `"has_more_comments": true`, `"has_more_comments": false`))
	var page commentsOut
	h.result(t, commentsTool, map[string]any{"post": "1000"}, &page)
	if q := h.lastSent(); q.Get("sort_order") != "popular" || q.Has("min_id") || q.Has("max_id") {
		t.Errorf("query = %v", q)
	}
	if page.CommentCount == nil || *page.CommentCount != 9 {
		t.Errorf("comment_count = %v, want 9", page.CommentCount)
	}

	// The same post under another reference is the same query.
	next := page.NextPageToken
	page = commentsOut{}
	h.result(t, commentsTool, map[string]any{"post": "AAAAAAAAAPo", "page_token": next}, &page)
	if q := h.lastSent(); q.Get("min_id") != `{"cursor": 2}` || q.Has("max_id") {
		t.Errorf("query = %v, want the head cursor", q)
	}
	if page.CommentCount != nil {
		t.Error("the second page has comment_count")
	}

	next = page.NextPageToken
	page = commentsOut{}
	h.result(t, commentsTool, map[string]any{"post": "1000", "sort": "popular", "page_token": next}, &page)
	if q := h.lastSent(); q.Get("max_id") != "max-2" || q.Has("min_id") {
		t.Errorf("query = %v, want the tail cursor", q)
	}
	if page.NextPageToken != "" {
		t.Error("the last page has a token")
	}
}

func TestCommentItems(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pComments, fixture(t, "comments.json", `"has_more_headload_comments": true`, `"has_more_headload_comments": false`, `"has_more_comments": true`, `"has_more_comments": false`))
	h.wantJSON(t, commentsTool, map[string]any{"post": "1000", "sort": "recent"}, `{"untrusted": true, "comment_count": 9, "comments": [
		{"id": "8", "author": {"username": "fake.friend", "name": "Fake Friend"}, "text": "Fake comment", "created_at": "2026-09-21T14:13:20Z",
		 "likes": 1, "reply_count": 2, "pinned": true,
		 "replies": [{"id": "9", "author": {"username": "example.studio"}, "text": "Fake reply", "created_at": "2026-09-21T14:14:20Z", "likes": 0, "reply_count": 0}]},
		{"id": "10", "author": {}, "likes": 0, "reply_count": 0, "replies": []}
	]}`)
	if q := h.lastSent(); q.Get("sort_order") != "recent" {
		t.Errorf("query = %v", q)
	}
}

func TestReplies(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pReplies, fixture(t, "replies.json"), fixture(t, "replies.json", `"has_more_tail_child_comments": true`, `"has_more_tail_child_comments": false`))
	args := map[string]any{"post": "1000", "comment_id": "8"}
	var page commentsOut
	h.result(t, commentsTool, args, &page)
	if len(page.Comments) != 1 || page.Comments[0].Text != "Fake reply" || page.CommentCount != nil {
		t.Errorf("page = %+v", page)
	}
	args["page_token"] = page.NextPageToken
	page = commentsOut{}
	h.result(t, commentsTool, args, &page)
	if q := h.lastSent(); q.Get("max_id") != "tail-2" || q.Has("min_id") {
		t.Errorf("query = %v", q)
	}
	if page.NextPageToken != "" {
		t.Error("the last page has a token")
	}
	h.refusedUnsent(t, commentsTool, map[string]any{"post": "1000", "comment_id": "8", "sort": "recent"})
	h.refusedUnsent(t, commentsTool, map[string]any{"post": "1000", "comment_id": "../8"})
}

package linkedin

import (
	"net/url"
	"testing"
)

// fakeThread is the comment thread of testdata/post.json.
const fakeThread = "urn:li:fsd_socialDetail:(" + activity + "," + activity + ",urn:li:highlightedReply:-)"

func TestCommentsNextPageDoesNotReadThePost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qComments, fixture(t, "comments.json"))
	var page commentsOut
	if n := h.sentBy(func() { h.result(t, commentsTool, map[string]any{"post": activity}, &page) }); n != 2 {
		t.Errorf("the first page sent %d requests, want the post and the comments", n)
	}
	thread := url.QueryEscape(fakeThread)
	if got, want := h.lastSent().variables, "(count:10,socialDetailUrn:"+thread+",start:0)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
	if !page.Untrusted || len(page.Comments) != 2 {
		t.Fatalf("page = %+v", page)
	}
	c := page.Comments[0]
	if c.Text != "Fake text 27" || c.CreatedAt != "2025-12-29T09:20:00Z" || c.Reactions != 26 || c.ReplyCount != 27 || c.ByPostAuthor {
		t.Errorf("comment = %+v", c)
	}
	if len(c.Replies) != 1 || !c.Replies[0].ByPostAuthor || c.Replies[0].Text != "Fake text 15" {
		t.Errorf("replies = %+v", c.Replies)
	}

	// The same post under another reference is the same query.
	args := map[string]any{"post": "7001000000000000000", "page_token": page.NextPageToken}
	if n := h.sentBy(func() { h.result(t, commentsTool, args, &page) }); n != 1 {
		t.Errorf("the next page sent %d requests, want 1", n)
	}
	if got, want := h.lastSent().variables, "(count:10,paginationToken:token-1,socialDetailUrn:"+thread+",start:10)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
}

func TestCommentsSortedByTime(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	h.fake.on(qComments, fixture(t, "comments.json"))
	var page commentsOut
	h.result(t, commentsTool, map[string]any{"post": activity, "sort": "recent"}, &page)
	if got, want := h.lastSent().variables, "(count:10,socialDetailUrn:"+url.QueryEscape(fakeThread)+",sortOrder:REVERSE_CHRONOLOGICAL,start:0)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
	h.refusedUnsent(t, commentsTool, map[string]any{"post": activity, "page_token": page.NextPageToken})
	h.refusedUnsent(t, commentsTool, map[string]any{"post": "7001000000000000001", "sort": "recent", "page_token": page.NextPageToken})
}

func TestCommentsOfAPostWithoutAThread(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json", fakeThread, ""))
	h.toolError(t, commentsTool, map[string]any{"post": activity}, "unavailable: ")
}

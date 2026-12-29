package linkedin

import (
	"strings"
	"testing"
)

func TestFeedLeavesOutTheAd(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qFeed, fixture(t, "feed.json"))
	var first, second postsOut
	h.result(t, feedTool, nil, &first)
	if len(first.Posts) != 9 || first.NextPageToken == "" || !first.Untrusted {
		t.Fatalf("posts = %d, token %q, untrusted %v", len(first.Posts), first.NextPageToken, first.Untrusted)
	}
	for _, p := range first.Posts {
		if p.URN == "urn:li:activity:7004000000000000000" {
			t.Error("the feed holds the sponsored post")
		}
	}
	if p := first.Posts[0]; p.Context != "Fake text 19" || p.Author.ProfileID != ownID {
		t.Errorf("post = %+v", p)
	}
	h.result(t, feedTool, map[string]any{"page_token": first.NextPageToken}, &second)
	if got, want := h.lastSent().variables, "(count:10,paginationToken:token-1,start:10)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
	if second.NextPageToken != "" {
		t.Error("the last page has a token")
	}
}

func TestFeedRefusesATokenOfAnotherTool(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qNotifications, fixture(t, "notifications.json"))
	var page notificationsOut
	h.result(t, notificationsTool, nil, &page)
	h.refusedUnsent(t, feedTool, map[string]any{"page_token": page.NextPageToken})
	h.refusedUnsent(t, feedTool, map[string]any{"page_token": strings.Repeat("!", 8)})
}

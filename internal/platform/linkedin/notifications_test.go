package linkedin

import "testing"

func TestNotifications(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qNotifications, fixture(t, "notifications.json"))
	var page notificationsOut
	h.result(t, notificationsTool, nil, &page)
	want := Notification{Type: "BIRTHDAY_PROP", Text: "Fake text 6", PublishedAt: "2025-12-29T09:20:00Z", URL: "https://www.linkedin.com/feed/?fake=7"}
	if !page.Untrusted || len(page.Notifications) != 2 || page.Notifications[0] != want {
		t.Errorf("page = %+v, want first %+v", page, want)
	}
	if page.UnseenCount == nil || *page.UnseenCount != 11 {
		t.Errorf("unseen_count = %v, want 11", page.UnseenCount)
	}
	var second notificationsOut
	h.result(t, notificationsTool, map[string]any{"page_token": page.NextPageToken}, &second)
	if second.UnseenCount != nil {
		t.Error("the second page has unseen_count")
	}
	if got, want := h.lastSent().variables, "(count:10,filterVanityName:all,start:10)"; got != want {
		t.Errorf("variables = %s, want %s", got, want)
	}
}

func TestNotificationsRefuseATokenOfAnotherTool(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qFeed, fixture(t, "feed.json"))
	var page postsOut
	h.result(t, feedTool, nil, &page)
	h.refusedUnsent(t, notificationsTool, map[string]any{"page_token": page.NextPageToken})
}

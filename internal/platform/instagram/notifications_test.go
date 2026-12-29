package instagram

import "testing"

func TestNotifications(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pInbox, fixture(t, "inbox.json"), fixture(t, "inbox.json", `"is_last_page": false`, `"is_last_page": true`))
	var first notificationsOut
	h.result(t, notificationsTool, nil, &first)
	h.wantJSON(t, notificationsTool, map[string]any{"page_token": first.NextPageToken}, `{"untrusted": true, "notifications": [
		{"type": "fake_like", "text": "fake.friend and fake.partner liked your post.", "published_at": "2026-09-21T14:13:20Z", "actor": "fake.friend", "post_ids": ["1000_9001"], "new": true},
		{"type": "fake_comment", "text": "fake.friend commented", "published_at": "2026-09-21T14:13:20Z", "comment": "Fake comment", "new": true},
		{"type": "fake_notice", "text": "Fake notice", "published_at": "2026-09-21T14:13:20Z"},
		{"type": "fake_empty"}
	]}`)
	if q := h.lastSent(); q.Get("max_id") != "inbox-2" || q.Get("pagination_first_record_timestamp") != "1790000000.123456" || q.Get("page_num") != "1" {
		t.Errorf("query = %v", q)
	}
	for _, r := range h.fake.sent() {
		if r.op == pInbox && r.params.Get("mark_as_seen") != "false" {
			t.Error("the read marks the notifications as seen")
		}
	}
}

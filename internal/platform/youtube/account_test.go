package youtube

import (
	"strings"
	"testing"
)

func TestFeeds(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	for feed, op := range map[string]string{
		"": "browse FEsubscriptions", feedSubscriptions: "browse FEsubscriptions", feedHome: "browse FEwhat_to_watch", feedHistory: pHistory,
	} {
		h.fake.on(op, list(videoItem))
		args := map[string]any{}
		if feed != "" {
			args["feed"] = feed
		}
		args["page_token"] = h.wantJSON(t, feedTool, args, `{"untrusted":true,"videos":[`+videoJSON+`]}`)
		if r := h.last(); r.op != op || !strings.Contains(r.cookie, "SAPISID="+testSID) {
			t.Errorf("feed %q sent %s with the cookie %q", feed, r.op, r.cookie)
		}
		h.fake.on("browse T2", list(videoItem))
		h.result(t, feedTool, args, new(videosOut))
	}
}

func TestSubscriptions(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on("browse FEchannels", list(channelItem))
	if next := h.wantJSON(t, subscriptionsTool, nil, `{"untrusted":true,"channels":[`+channelJSON+`]}`); next == "" {
		t.Error("no page token")
	}
}

func TestOwnPlaylists(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on("browse FEplaylist_aggregation", list(playlistItem))
	h.fake.on("browse VLWL", playlistPage())
	lists := h.wantJSON(t, playlistsTool, nil, `{"untrusted":true,"playlists":[`+playlistJSON+`]}`)
	videos := h.wantJSON(t, playlistsTool, map[string]any{"playlist": "WL"}, `{"untrusted":true,"videos":[`+videoJSON+`]}`)
	if r := h.last(); !strings.Contains(r.cookie, "SAPISID="+testSID) {
		t.Error("a private playlist is read without the session")
	}
	h.refusedUnsent(t, playlistsTool, map[string]any{"playlist": "WL", "page_token": lists})
	h.refusedUnsent(t, playlistsTool, map[string]any{"page_token": videos})
}

func TestNotifications(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pNotifications, in(`"onResponseReceivedEndpoints":[{"openPopupAction":{"popup":{"multiPageMenuRenderer":{"sections":[{"multiPageMenuNotificationSectionRenderer":{"items":[
		{"notificationRenderer":{"notificationId":"77","title":{"simpleText":"Bob"},"shortMessage":{"runs":[{"text":"Uploaded: "},{"text":"Boilers"}]},
			"sentTimeText":{"simpleText":"3 hours ago"},"read":true,"navigationEndpoint":{"commandMetadata":{"webCommandMetadata":{"url":"/watch?v=`+listedVideo+`"}},"watchEndpoint":{"videoId":"`+listedVideo+`"}}}},
		{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"N2"}}}}]}}]}}}}]`))
	h.fake.on("browse N2", in(`"onResponseReceivedEndpoints":[{"appendContinuationItemsAction":{"continuationItems":[
		{"notificationRenderer":{"notificationId":"78","shortMessage":{"simpleText":"Bob replied: Blue"},"sentTimeText":{"simpleText":"1 day ago"},
			"navigationEndpoint":{"getCommentsFromInboxCommand":{"videoId":"`+testVideo+`","linkedCommentId":"c1.r9"}}}}]}}]`))
	args := map[string]any{}
	args["page_token"] = h.wantJSON(t, notificationsTool, args, `{"untrusted":true,"notifications":[{"id":"77","title":"Bob","text":"Uploaded: Boilers",
		"sent":"3 hours ago","read":true,"url":"https://www.youtube.com/watch?v=`+listedVideo+`","video_id":"`+listedVideo+`"}]}`)
	if next := h.wantJSON(t, notificationsTool, args, `{"untrusted":true,"notifications":[
		{"id":"78","text":"Bob replied: Blue","sent":"1 day ago","read":false,"video_id":"`+testVideo+`","comment_id":"c1.r9"}]}`); next != "" {
		t.Errorf("next page token = %q, want none", next)
	}
}

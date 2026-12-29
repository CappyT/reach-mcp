package reddit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	inboxTool      = "reddit_get_inbox"
	inboxOp        = "GetInboxNotificationFeedV2"
	badgeOp        = "BadgeCountV2"
	liveCommentsOp = "LiveCommentsByIds"
)

func inboxHarness(t *testing.T) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 20, (*Adapter).inboxTool)
	h.importJDoe42(t)
	h.fake.SetOperation(inboxOp, testdataResponse(t, "inbox/page.json"))
	h.fake.SetOperation(badgeOp, testdataResponse(t, "inbox/badge.json"))
	h.fake.SetOperation(hydrateOp, testdataResponse(t, "inbox/posts.json"))
	h.fake.SetOperation(liveCommentsOp, testdataResponse(t, "inbox/comments.json"))
	return h
}

func notificationIDs(out inboxOut) string {
	ids := []string{}
	for _, n := range out.Notifications {
		ids = append(ids, n.ID)
	}
	return strings.Join(ids, ",")
}

// sentIDs returns the ids variable of the last call of operation op.
func sentIDs(t *testing.T, h *adapterHarness, op string) string {
	t.Helper()
	var vars struct{ IDs []string }
	if err := json.Unmarshal(h.fake.LastVariables(op), &vars); err != nil {
		t.Fatalf("%s variables: %v", op, err)
	}
	return strings.Join(vars.IDs, ",")
}

func TestInboxRepliesOnly(t *testing.T) {
	h := inboxHarness(t)

	var out inboxOut
	h.result(t, inboxTool, map[string]any{"filter": "replies"}, &out)

	want := []Notification{
		{
			ID: "n1", Type: "comment_reply", Title: "u/alice replied to your comment in r/golang",
			Body: "the **full** comment one", Author: "alice", Subreddit: "golang",
			PostID: "t3_a1", PostTitle: "First post", CommentID: "t1_c1", SentAt: "2026-10-01T19:00:00Z", Unread: true,
			URL: "https://www.reddit.com/r/golang/comments/a1/first_post/c1/?context=3",
		},
		{ // LiveCommentsByIds returns this comment as deleted.
			ID: "n2", Type: "post_reply", Title: "u/bob replied to your post in r/golang",
			Body: "preview two", Author: "bob", Subreddit: "golang",
			PostID: "t3_a1", PostTitle: "First post", CommentID: "t1_c2", SentAt: "2026-10-01T18:00:00Z",
			URL: "https://www.reddit.com/r/golang/comments/a1/first_post/c2/",
		},
	}
	if !reflect.DeepEqual(out.Notifications, want) {
		t.Errorf("notifications = %+v\nwant %+v", out.Notifications, want)
	}
	if got := sentIDs(t, h, liveCommentsOp); got != "t1_c1,t1_c2" {
		t.Errorf("comments read = %s, want those of the returned items", got)
	}
}

func TestInboxAllNotifications(t *testing.T) {
	h := inboxHarness(t)

	var out inboxOut
	h.result(t, inboxTool, nil, &out)

	// n4 is under an NSFW post, n5 under a deleted one, n6 names no post.
	if got := notificationIDs(out); got != "n1,n2,n3,n7,n8" {
		t.Fatalf("ids = %s, want n1,n2,n3,n7,n8", got)
	}
	if out.UnseenCount == nil || *out.UnseenCount != 2 {
		t.Errorf("unseen_count = %v, want the 2 of the inbox tab", out.UnseenCount)
	}
	if n := out.Notifications[2]; n.Type != "username_mention" || n.Body != "preview three" || n.PostID != "t3_b1" {
		t.Errorf("a mention whose comment Reddit does not return = %+v, want its preview", n)
	}
	if n := out.Notifications[3]; n.Type != "moderated_sr_new_modmail" || n.PostID != "" || n.CommentID != "" || n.Author != "" {
		t.Errorf("modmail = %+v, want no post, comment or author", n)
	}
	if n := out.Notifications[4]; n.PostID != "t3_a1" || n.PostTitle != "First post" {
		t.Errorf("award = %+v, want the post of its target link", n)
	}
	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(inboxOp), &vars); err != nil || vars["includeAnnouncement"] != false || vars["pageSize"] != 20.0 {
		t.Errorf("variables = %v (%v), want 20 items without announcements", vars, err)
	}
}

func TestInboxIncludeNSFWKeepsItemsWithoutAPost(t *testing.T) {
	h := inboxHarness(t)

	var out inboxOut
	h.result(t, inboxTool, map[string]any{"include_nsfw": true, "filter": "replies"}, &out)

	if got := notificationIDs(out); got != "n1,n2,n4,n5,n6" {
		t.Fatalf("ids = %s, want n1,n2,n4,n5,n6", got)
	}
	if n := out.Notifications[3]; n.PostID != "t3_gone" || n.PostTitle != "" || n.Subreddit != "" {
		t.Errorf("a reply under a deleted post = %+v, want no title and no subreddit", n)
	}
}

func TestInboxUnreadMentions(t *testing.T) {
	h := inboxHarness(t)

	var out inboxOut
	h.result(t, inboxTool, map[string]any{"unread_only": true}, &out)
	if got := notificationIDs(out); got != "n1,n3" {
		t.Errorf("unread ids = %s, want n1,n3", got)
	}
	out = inboxOut{}
	h.result(t, inboxTool, map[string]any{"filter": "mentions"}, &out)
	if got := notificationIDs(out); got != "n3" {
		t.Errorf("mentions = %s, want n3", got)
	}
}

func TestInboxBodyCut(t *testing.T) {
	h := inboxHarness(t)
	h.a.limits.BodyCut = 7

	var out inboxOut
	h.result(t, inboxTool, map[string]any{"filter": "replies"}, &out)
	if n := out.Notifications[0]; n.Body != "the **f" || !n.BodyTruncated {
		t.Errorf("body = %q, truncated %v", n.Body, n.BodyTruncated)
	}
}

func TestInboxPageWithoutAMatch(t *testing.T) {
	h := inboxHarness(t)
	h.fake.SetOperation(inboxOp, reddittest.Response{Body: `{"data":{"notificationInboxV2":{"elements":{
		"pageInfo":{"endCursor":"cursor-1","hasNextPage":true},"edges":[{"node":{"__typename":"InboxNotificationV2","id":"n1",
			"title":"Happy cake day","body":"","deeplinkUrl":"https://www.reddit.com/","sentAt":"2026-10-01T08:00:00.000000+0000",
			"readAt":null,"comment":null,"context":{"__typename":"BasicInboxNotificationContext","messageType":"CAKE_DAY"}}}]}}}}`})

	var out inboxOut
	h.result(t, inboxTool, map[string]any{"filter": "replies"}, &out)
	if out.Notifications == nil || len(out.Notifications) != 0 || out.NextPageToken == "" {
		t.Errorf("result = %+v, want an empty list and a page token", out)
	}
	if n := h.fake.Calls(hydrateOp) + h.fake.Calls(liveCommentsOp); n != 0 {
		t.Errorf("%d reads for an empty list of ids", n)
	}
}

func TestInboxSecondPage(t *testing.T) {
	h := inboxHarness(t)
	args := map[string]any{"filter": "replies", "unread_only": true}
	var first inboxOut
	h.result(t, inboxTool, args, &first)

	args["page_token"] = first.NextPageToken
	var second inboxOut
	h.result(t, inboxTool, args, &second)
	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(inboxOp), &vars); err != nil || vars["after"] != "cursor-1" {
		t.Errorf("variables = %v (%v), want the cursor of the first page", vars, err)
	}
	if second.UnseenCount != nil || h.fake.Calls(badgeOp) != 1 {
		t.Errorf("unseen_count = %v after %d badge calls, want it on the first page only", second.UnseenCount, h.fake.Calls(badgeOp))
	}

	calls := h.fake.Requests()
	for _, other := range []map[string]any{
		{"filter": "mentions", "unread_only": true},
		{"filter": "replies"},
	} {
		other["page_token"] = first.NextPageToken
		h.toolError(t, inboxTool, other, tools.CodeInvalidArgument)
	}
	if got := h.fake.Requests() - calls; got != 0 {
		t.Errorf("refused calls sent %d requests", got)
	}
}

func TestInboxIsUntrusted(t *testing.T) {
	inboxHarness(t).wantUntrusted(t, inboxTool, nil)
}

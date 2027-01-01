package twitter

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/CappyT/go-twitter/model"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
)

const (
	dataUser         = "user_result_by_screen_name.result"
	dataUserPosts    = dataUser + ".profile_with_replies_timeline_v2.timeline"
	dataOriginals    = dataUser + ".profile_user_originals_timeline.timeline"
	dataUserReplies  = dataUser + ".profile_user_replies_timeline.timeline"
	dataSearch       = "search_by_raw_query.search_timeline.timeline"
	dataConversation = "threaded_conversation_with_injections_v2"
)

func ids(posts []Post) []string {
	var out []string
	for _, p := range posts {
		out = append(out, p.ID)
	}
	return out
}

func TestGetProfile(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pProfile, profile(twittertest.User("2", "bob", "Bob", m{
		"profile_bio":               m{"description": "Boilers"},
		"verification":              m{"is_blue_verified": true, "verified_type": "Business"},
		"relationship_perspectives": m{"following": true, "followed_by": false},
	})))
	h.wantJSON(t, "x_get_profile", map[string]any{"user": "https://x.com/bob"}, `{
		"untrusted": true, "id": "2", "handle": "bob", "name": "Bob", "verified": true, "url": "https://x.com/bob",
		"bio": "Boilers", "organization": "business", "joined_at": "2017-07-14T02:40:00Z",
		"followers": 10, "following": 2, "posts": 3, "followed_by_account": true, "follows_account": false}`)
	if got := h.last().Variables["screenName"]; got != "bob" {
		t.Errorf("read the profile of %v", got)
	}

	h.fake.On(pProfile, profile(ada))
	var out profileOut
	h.result(t, "x_get_profile", nil, &out)
	if out.Handle != "ada" || h.last().Variables["screenName"] != "ada" || out.FollowedByAccount != nil {
		t.Errorf("own profile = %+v", out)
	}
}

// The Account is now @countess. Nobody or another user has its old handle.
func TestRenamedAccount(t *testing.T) {
	countess := twittertest.User("1", "countess", "Ada")
	other := twittertest.User("9", "ada", "Another Ada")
	posts := func(p m) reply {
		return twittertest.Data(dataUserPosts, twittertest.Timeline("", twittertest.PostEntry(p)))
	}
	nobody := reply{Body: `{"data":{"user_result_by_screen_name":{}}}`}
	now := twittertest.Post("100", countess, "Hello steam")
	for name, tc := range map[string]struct {
		tool, op string
		old, new reply
	}{
		"profile, free handle":  {"x_get_profile", pProfile, nobody, profile(countess)},
		"profile, taken handle": {"x_get_profile", pProfile, profile(other), profile(countess)},
		"posts, free handle":    {userPostsTool, pUserPosts, nobody, posts(now)},
		"posts, taken handle":   {userPostsTool, pUserPosts, posts(twittertest.Post("900", other, "Hi")), posts(now)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			h.fake.On(pMe, twittertest.Data("viewer.user_results", countess))
			h.fake.On(tc.op, tc.old, tc.new)
			text, isErr := h.callTool(t, tc.tool, nil)
			if isErr || !strings.Contains(text, `"handle":"countess"`) || strings.Contains(text, `"id":"9`) {
				t.Errorf("result = %s", text)
			}
			if got := h.last().Variables["screenName"]; got != "countess" {
				t.Errorf("the second read asked for %v", got)
			}
			if got := h.stored(t).Handle; got != "countess" {
				t.Errorf("stored handle = %q", got)
			}
			if n := h.sentBy(func() { h.callTool(t, tc.tool, nil) }); n != 1 {
				t.Errorf("the next call sent %d requests, want 1", n)
			}
		})
	}
}

// X names the same handle again, so a second read would change nothing.
func TestOwnHandleThatXDoesNotServe(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pProfile, reply{Body: `{"data":{}}`})
	if n := h.sentBy(func() { h.toolError(t, "x_get_profile", nil, "not_found: ") }); n != 2 {
		t.Errorf("sent %d requests, want the profile and the account", n)
	}
	h.fake.On(pProfile, profile(twittertest.User("9", "ada", "Another Ada")))
	h.toolError(t, "x_get_profile", nil, "upstream: x sent another user")
	h.fake.On(pMe, loginRequired)
	h.toolError(t, "x_get_profile", nil, "needs_import: ")
}

func TestGetUserPosts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	answer := twittertest.Post("101", ada, "I agree", m{"reply_to_results": m{"rest_id": "200"}, "reply_to_user_results": bob})
	// X sends the post of Bob because the reply of Ada answers it.
	page := twittertest.Timeline("page-2", twittertest.PostEntry(bobPost), twittertest.PostEntry(answer), twittertest.PostEntry(adaPost))
	h.fake.On(pUserPosts, twittertest.Data(dataUserPosts, page))
	h.fake.On(pOriginals, twittertest.Data(dataOriginals, page))
	h.fake.On(pUserReplies, twittertest.Data(dataUserReplies, page))
	for name, tc := range map[string]struct {
		args map[string]any
		op   string
		want []string
	}{
		"own":          {nil, pUserPosts, []string{"101", "100"}},
		"another user": {map[string]any{"user": "@BOB"}, pUserPosts, []string{"200"}},
		"originals":    {map[string]any{"filter": filterOriginals}, pOriginals, []string{"101", "100"}},
		"replies":      {map[string]any{"filter": filterReplies}, pUserReplies, []string{"101", "100"}},
	} {
		var out postsOut
		h.result(t, userPostsTool, tc.args, &out)
		if got := ids(out.Posts); !slices.Equal(got, tc.want) || h.last().Op != tc.op || out.NextPageToken == "" || !out.Untrusted {
			t.Errorf("%s: posts %v by %s, want %v by %s", name, got, h.last().Op, tc.want, tc.op)
		}
	}
	var out postsOut
	h.result(t, userPostsTool, nil, &out)
	if p := out.Posts[0]; p.ReplyToID != "200" || p.ReplyToHandle != "bob" {
		t.Errorf("reply = %+v", p)
	}
}

func TestGetPost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	long := strings.Repeat("a", h.a.limits.BodyCut+1)
	h.fake.On(pPost, post(twittertest.Post("200", bob, long, m{
		"views": m{},
		"media_entities2": []m{{"id_str": "8", "type": "video", "media_url_https": "https://pbs.example/8.jpg", "ext_alt_text": "a boiler",
			"video_info": m{"duration_millis": 2500, "variants": []m{{"bitrate": 1, "content_type": "video/mp4", "url": "https://video.example/8.mp4"}}}}},
		"quoted_tweet_results": adaPost, "perspective": m{"favorited": true},
	})))
	h.wantJSON(t, "x_get_post", map[string]any{"post": "https://x.com/bob/status/200?s=20"}, `{
		"untrusted": true, "id": "200", "url": "https://x.com/bob/status/200", "author": {"id": "2", "handle": "bob", "name": "Bob"},
		"text": "`+long[1:]+`", "text_truncated": true, "published_at": "2026-09-21T14:13:20Z",
		"media": [{"kind": "video", "url": "https://pbs.example/8.jpg", "video_url": "https://video.example/8.mp4", "alt_text": "a boiler", "duration_seconds": 2}],
		"counts": {"likes": 3, "reposts": 1, "quotes": 0, "replies": 2, "bookmarks": 4}, "liked": true,
		"quoted": {"id": "100", "url": "https://x.com/ada/status/100", "author": {"id": "1", "handle": "ada", "name": "Ada"},
			"text": "Hello steam", "published_at": "2026-09-21T14:13:20Z",
			"counts": {"likes": 3, "reposts": 1, "quotes": 0, "replies": 2, "bookmarks": 4, "views": 120}}}`)
}

func TestRepostHasTheTextOfTheOriginalOnly(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	original := twittertest.Post("200", bob, "Hello boiler", m{"quoted_tweet_results": twittertest.Post("300", carl, "Old")})
	repost := twittertest.Post("102", ada, "RT @bob: Hello boi", m{"legacy": m{"retweeted_status_results": original}})
	h.fake.On(pPost, post(repost))
	var out postOut
	h.result(t, "x_get_post", map[string]any{"post": "102"}, &out)
	if out.ID != "102" || out.Author.Handle != "ada" || out.Text != "" || out.Counts != nil {
		t.Errorf("repost = %+v", out.PostFields)
	}
	if out.RepostOf == nil || out.RepostOf.Text != "Hello boiler" || out.Quoted == nil || out.Quoted.ID != "300" {
		t.Errorf("original %+v, quoted %+v", out.RepostOf, out.Quoted)
	}
}

func TestGetReplies(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	reply1 := twittertest.Post("201", carl, "Why?", m{"reply_to_results": m{"rest_id": "200"}})
	first := twittertest.Data(dataConversation, twittertest.Timeline("page-2",
		twittertest.PostEntry(adaPost), twittertest.PostEntry(bobPost), twittertest.PostEntry(reply1)))
	first.Body = strings.Replace(first.Body, `{"data":{`, `{"data":{"tweet_result_by_rest_id":`+bobPostJSON+`,`, 1)
	h.fake.On(pConversation, first, twittertest.Data(dataConversation, twittertest.Timeline("", twittertest.PostEntry(reply1))))
	var out repliesOut
	h.result(t, repliesTool, map[string]any{"post": "200", "sort": sortRecent}, &out)
	if out.Post == nil || out.Post.ID != "200" || !slices.Equal(ids(out.Ancestors), []string{"100"}) || !slices.Equal(ids(out.Replies), []string{"201"}) {
		t.Errorf("conversation = %+v", out)
	}
	if got := h.last().Variables["rankingMode"]; got != "Recency" {
		t.Errorf("order = %v", got)
	}
	var later repliesOut
	h.result(t, repliesTool, map[string]any{"post": "200", "sort": sortRecent, "page_token": out.NextPageToken}, &later)
	if later.Post != nil || later.Ancestors != nil || len(later.Replies) != 1 || later.NextPageToken != "" || h.last().Variables["cursor"] != "page-2" {
		t.Errorf("page 2 = %+v", later)
	}
}

const bobPostJSON = `{"rest_id":"200","result":{"__typename":"Tweet","rest_id":"200","core":{"user_results":{}},"details":{"full_text":"Hello"}}}`

func TestGetFeed(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	page := twittertest.Timeline("page-2", twittertest.PostEntry(bobPost))
	h.fake.On(pForYou, twittertest.Data(dataHome, page))
	h.fake.On(pFollowing, twittertest.Data(dataHome, page))
	h.fake.On(pBookmarks, twittertest.Data("bookmark_timeline_v2.timeline", page))
	for source, op := range map[string]string{"": pForYou, sourceForYou: pForYou, sourceFollowing: pFollowing, sourceBookmarks: pBookmarks} {
		args := map[string]any{}
		if source != "" {
			args["source"] = source
		}
		var out postsOut
		h.result(t, feedTool, args, &out)
		if h.last().Op != op || len(out.Posts) != 1 || out.NextPageToken == "" {
			t.Errorf("source %q: read %s, got %+v", source, h.last().Op, out)
		}
	}
}

// following answers with the posts from first down to last.
func following(next string, first, last int) reply {
	var entries []m
	for id := first; id >= last; id-- {
		entries = append(entries, twittertest.PostEntry(twittertest.Post(strconv.Itoa(id), bob, "")))
	}
	return twittertest.Data(dataHome, twittertest.Timeline(next, entries...))
}

// readFollowing reads the page at token and returns its ids.
func (h *harness) readFollowing(t *testing.T, token string) ([]string, string) {
	t.Helper()
	args := map[string]any{"source": sourceFollowing}
	if token != "" {
		args["page_token"] = token
	}
	var out postsOut
	h.result(t, feedTool, args, &out)
	if len(out.Posts) > followingPage {
		t.Errorf("a page has %d posts", len(out.Posts))
	}
	return ids(out.Posts), out.NextPageToken
}

func span(first, last int) []string {
	var out []string
	for id := first; id >= last; id-- {
		out = append(out, strconv.Itoa(id))
	}
	return out
}

// X answers with 95 posts at a time. Between two calls new posts come in and push
// the oldest ones to the next page.
func TestFollowingLosesNoPost(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pFollowing, following("old", 1095, 1001))
	got, token := h.readFollowing(t, "")
	h.fake.On(pFollowing, following("new", 1105, 1011))
	for h.last().Variables["cursor"] == nil {
		var page []string
		page, token = h.readFollowing(t, token)
		got = append(got, page...)
		if len(got) == 95 {
			h.fake.On(pFollowing, following("", 1010, 1001))
		}
		if len(got) > 105 {
			break
		}
	}
	if c := h.last().Variables["cursor"]; c != "new" || token != "" {
		t.Errorf("read the cursor %v, token %q", c, token)
	}
	slices.Sort(got)
	slices.Reverse(got)
	if !slices.Equal(got, span(1105, 1001)) {
		t.Errorf("posts %v", got)
	}
}

// splitAll reads pages, one after the other, and returns the ids of the results. The
// last page repeats.
func splitAll(t *testing.T, pages ...[]string) []string {
	t.Helper()
	var got []string
	tok := pageToken{Tool: feedTool, Query: []string{sourceFollowing}}
	for range 10 {
		var page model.PostPage
		for _, id := range pages[0] {
			page.Posts = append(page.Posts, model.Post{ID: id})
		}
		if len(pages) > 1 {
			pages = pages[1:]
		}
		found, next := tok.split(&page)
		for _, p := range found {
			got = append(got, p.ID)
		}
		if next == "" {
			return got
		}
		var err error
		if tok, err = readPageToken(next, feedTool, sourceFollowing); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("no end after %d posts", len(got))
	return nil
}

func TestSplitOfAPageThatChanges(t *testing.T) {
	sorted := func(ids []string) []string {
		ids = slices.Clone(ids)
		slices.Sort(ids)
		return ids
	}
	all := span(1095, 1040)
	last := all[followingPage-1]
	without := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return id == last })
	for name, second := range map[string][]string{
		"the last returned post moves to the end": append(slices.Clone(without), last),
		"the last returned post moves to the top": append([]string{last}, without...),
		"the last returned post is gone":          without,
		"a post is there again":                   append(append(slices.Clone(all[:30]), all[1]), all[30:]...),
	} {
		if got := splitAll(t, all, second); !slices.Equal(sorted(got), sorted(all)) {
			t.Errorf("%s: posts %v", name, got)
		}
	}
	// A post without an id cannot be named in a token, so it ends the page.
	if got := splitAll(t, append([]string{""}, all...)); len(got) != len(all)+1 || got[len(all)] != "" {
		t.Errorf("posts %v", got)
	}
	// The next page of X starts at its top, also when it holds a returned post.
	tok := pageToken{Tool: feedTool, Query: []string{sourceFollowing}, Seen: packIDs([]uint64{1050})}
	next, err := readPageToken(tok.next("page-2"), feedTool, sourceFollowing)
	if err != nil || next.Cursor != "page-2" || next.Seen != nil {
		t.Errorf("next page = %+v, %v", next, err)
	}
}

func TestCutThreads(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	reply1 := twittertest.Post("201", carl, "Why?", m{"reply_to_results": m{"rest_id": "200"}})
	item := func(entry m) m { return m{"entry_id": entry["entry_id"], "item": entry["content"]} }
	first := twittertest.Data(dataConversation, twittertest.Timeline("page-2", twittertest.PostEntry(bobPost), m{
		"entry_id": "conversationthread-201", "content": m{"__typename": "TimelineTimelineModule", "items": []m{
			item(twittertest.PostEntry(reply1)),
			{"entry_id": "cursor", "item": m{"itemContent": m{"__typename": "TimelineTimelineCursor", "cursor_type": "ShowMore", "value": "rest"}}},
		}},
	}))
	first.Body = strings.Replace(first.Body, `{"data":{`, `{"data":{"tweet_result_by_rest_id":`+bobPostJSON+`,`, 1)
	h.fake.On(pConversation, first, twittertest.Data(dataConversation, m{"instructions": []m{{
		"__typename": "TimelineAddToModule", "module_items": []m{item(twittertest.PostEntry(twittertest.Post("202", bob, "Because")))},
	}}}))
	var out repliesOut
	h.result(t, repliesTool, map[string]any{"post": "200"}, &out)
	if len(out.CutThreads) != 1 || out.CutThreads[0].AfterID != "201" || !slices.Equal(ids(out.Replies), []string{"201"}) {
		t.Fatalf("conversation = %+v", out)
	}
	h.result(t, repliesTool, map[string]any{"post": "200", "page_token": out.CutThreads[0].PageToken}, &out)
	if got := h.last().Variables["cursor"]; got != "rest" || !slices.Equal(ids(out.Replies), []string{"202"}) {
		t.Errorf("read the cursor %v, got %+v", got, out)
	}
}

// A post that go-twitter cannot read, or that X hides, stays visible.
func TestPostsWithoutAnAuthor(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	broken := twittertest.Post("300", bob, "Hello", m{"core": m{"heart": 1}})
	hidden := m{"rest_id": "301", "result": m{"__typename": "TweetTombstone", "tombstone": m{"text": m{"text": "Limited"}}}}
	page := twittertest.Timeline("", twittertest.PostEntry(broken), twittertest.PostEntry(hidden), twittertest.PostEntry(bobPost))
	h.fake.On(pUserPosts, twittertest.Data(dataUserPosts, page))
	h.wantJSON(t, userPostsTool, map[string]any{"user": "carl"}, `{"untrusted": true, "posts": [
		{"id": "300", "unavailable": "`+unreadableMsg+`"}, {"id": "301", "unavailable": "Limited"}]}`)
}

func TestQuoteWithOnlyAnID(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pPost, post(twittertest.Post("200", bob, "Hello", m{"quoted_tweet_results": m{"rest_id": "300"}})))
	var out postOut
	h.result(t, "x_get_post", map[string]any{"post": "200"}, &out)
	if out.Quoted == nil || out.Quoted.ID != "300" || out.Quoted.Unavailable == "" {
		t.Errorf("quote = %+v", out.Quoted)
	}
}

func TestUnknownLayouts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pForYou, twittertest.Data("home.home_timeline_urt", m{"orders": []m{}}))
	h.toolError(t, feedTool, nil, "internal: "+outdatedMsg)
	h.fake.On(pPost, post(twittertest.Post("200", bob, "Hi", m{"details": m{}})))
	h.toolError(t, "x_get_post", map[string]any{"post": "200"}, "internal: "+outdatedMsg)
	h.fake.On(pInbox, twittertest.Data("get_initial_chat_page", m{"items": []m{}}))
	h.toolError(t, conversationsTool, nil, "internal: "+outdatedMsg)
	if h.dead(t) {
		t.Error("the layout marked the account")
	}

	h.fake.On(pSearch, twittertest.Data(dataSearch, twittertest.Timeline("", twittertest.UserEntry(twittertest.User("2", "", "Bob")))))
	h.wantJSON(t, searchTool, map[string]any{"query": "steam", "type": typePeople}, `{"untrusted": true, "people": [{"id": "2", "unreadable": true}]}`)
	h.fake.On(pNotifications, twittertest.Data("viewer_v2.user_results.result.notification_timeline.timeline",
		twittertest.Timeline("", m{"entry_id": "notification-A", "content": m{"__typename": "TimelineCard"}})))
	h.wantJSON(t, notificationsTool, nil, `{"untrusted": true, "notifications": [{"id": "A", "unread": false, "unreadable": true}]}`)
	h.fake.On(pMessages, twittertest.Data("get_conversation_page", m{"has_more": false, "encoded_message_events": []string{"?"}}))
	h.wantJSON(t, messagesTool, map[string]any{"conversation_id": "1:2"}, `{"untrusted": true, "messages": [{"id": "", "own": false, "unreadable": true}]}`)
}

func TestSearch(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pSearch, twittertest.Data(dataSearch, twittertest.Timeline("", twittertest.PostEntry(bobPost), twittertest.UserEntry(carl))))
	for kind, product := range map[string]string{typeTop: "Top", typeLatest: "Latest", typePeople: "People"} {
		var out searchOut
		h.result(t, searchTool, map[string]any{"query": "steam", "type": kind}, &out)
		if v := h.last().Variables; v["rawQuery"] != "steam" || v["product"] != product {
			t.Errorf("%s: variables %v", kind, v)
		}
		if people := kind == typePeople; (len(out.People) == 1) != people || (len(out.Posts) == 1) == people || out.NextPageToken != "" {
			t.Errorf("%s: result %+v", kind, out)
		}
	}
	// An empty page stays a list.
	h.fake.On(pSearch, twittertest.Data(dataSearch, twittertest.Timeline("", twittertest.UserEntry(carl))))
	h.wantJSON(t, searchTool, map[string]any{"query": "steam"}, `{"untrusted": true, "posts": []}`)
}

func TestGetNotifications(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	like := m{"entry_id": "notification-AAA", "sort_index": "50", "content": m{
		"__typename": "TimelineTimelineItem", "client_event_info": m{"element": "users_liked_your_tweet"},
		"itemContent": m{"__typename": "TimelineNotification", "rich_message": m{"text": "Bob liked your post"},
			"timestamp_ms": "2026-09-21T14:13:20.000Z", "url": m{"url": "https://x.com/ada/status/100"},
			"template": m{
				"from_users":     []m{{"__typename": "TimelineNotificationUserRef", "id_results": bob}},
				"target_objects": []m{{"__typename": "TimelineNotificationTweetRef", "id_results": adaPost}},
			}},
	}}
	mention := twittertest.PostEntry(bobPost)
	h.fake.On(pNotifications, twittertest.Data("viewer_v2.user_results.result.notification_timeline.timeline", twittertest.Timeline("older", like, mention)))
	var out notificationsOut
	h.result(t, notificationsTool, nil, &out)
	if len(out.Notifications) != 2 || out.NextPageToken == "" || h.last().Variables["timelineType"] != "All" {
		t.Fatalf("result = %+v", out)
	}
	n := out.Notifications[0]
	if n.Kind != "users_liked_your_tweet" || n.Text != "Bob liked your post" || n.CreatedAt != "2026-09-21T14:13:20Z" ||
		len(n.Users) != 1 || n.Users[0].Handle != "bob" || len(n.Posts) != 1 || n.Posts[0].ID != "100" {
		t.Errorf("like = %+v", n)
	}
	if p := out.Notifications[1].Post; p == nil || p.ID != "200" {
		t.Errorf("mention = %+v", out.Notifications[1])
	}
	h.result(t, notificationsTool, map[string]any{"filter": filterMentions}, &out)
	if got := h.last().Variables["timelineType"]; got != "Mentions" {
		t.Errorf("filter = %v", got)
	}
}

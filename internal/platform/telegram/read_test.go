package telegram

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/CappyT/go-telegram/telegramtest"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	adaJSON  = `{"id":"1002","type":"user","name":"Ada Example","username":"ada_example"}`
	olgaJSON = `{"id":"1001","type":"user","name":"Olga Example","username":"olga_example"}`

	msg101 = `{"id":101,"chat_id":"1002","sender":` + olgaJSON + `,"own":true,"sent_at":"2026-12-01T10:41:00Z","text":"Hello Ada, the train leaves at nine"}`
	msg102 = `{"id":102,"chat_id":"1002","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T10:42:00Z","text":"Good, see you at the station"}`
	msg91  = `{"id":91,"chat_id":"-2001","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T10:31:00Z","text":"Next book: see the list","links":[{"text":"see the list","url":"https://example.com/books"}]}`
	post19 = `{"id":19,"chat_id":"-1000000003001","own":true,"sent_at":"2026-12-01T09:19:00Z","text":"The train line opens","views":900,"forwards":3,"url":"https://t.me/example_news/19"}`
	post20 = `{"id":20,"chat_id":"-1000000003001","own":true,"sent_at":"2026-12-01T09:20:00Z","text":"Second train line","views":1200,"forwards":14,"replies":2,
		"reactions":[{"emoji":"\ud83d\udc4d","count":30},{"emoji":"\ud83d\udd25","count":5}],"url":"https://t.me/example_news/20"}`
	talk51  = `{"id":51,"chat_id":"-1000000003002","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T09:51:00Z","text":"Finally","reply_to":{"message_id":50},"url":"https://t.me/c/3002/51"}`
	talk52  = `{"id":52,"chat_id":"-1000000003002","sender":` + olgaJSON + `,"own":true,"sent_at":"2026-12-01T09:52:00Z","text":"It took years","reply_to":{"message_id":51},"url":"https://t.me/c/3002/52"}`
	forum11 = `{"id":11,"chat_id":"-1000000003003","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T09:11:00Z","text":"How do I start?","topic":10,"url":"https://t.me/c/3003/11"}`
	forum12 = `{"id":12,"chat_id":"-1000000003003","sender":` + olgaJSON + `,"own":true,"sent_at":"2026-12-01T09:12:00Z","text":"Read the guide","reply_to":{"message_id":11},"topic":10,"url":"https://t.me/c/3003/12"}`
	forum13 = `{"id":13,"chat_id":"-1000000003003","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T09:13:00Z","text":"Welcome everybody","topic":1,"url":"https://t.me/c/3003/13"}`

	otherChannel = `{"id":"-1000000003004","type":"channel","name":"Other Channel","username":"other_channel"}`
	bookClub     = `"id":"-2001","type":"group","name":"Book club","members":2,"unread":0,"last_message":` + msg91
	exampleForum = `"id":"-1000000003003","type":"supergroup","name":"Example Forum","members":2,"forum":true,"unread":1,"unread_mentions":1,"last_message":` + forum13
)

var msg103 = `{"id":103,"chat_id":"1002","sender":` + adaJSON + `,"own":false,"sent_at":"2026-12-01T10:43:00Z","text":"The ticket","media":{"kind":"photo","size":` + photoSize() + `,"width":40,"height":30}}`

// photoSize returns the size of the photo of telegramtest, a gray PNG of 40x30.
// It differs between versions of Go.
func photoSize() string {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 40, 30))); err != nil {
		panic(err)
	}
	return strconv.Itoa(b.Len())
}

func TestReadTools(t *testing.T) {
	_, s := toolHarness(t)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		want string
	}{
		"search": {searchTool, map[string]any{"query": "channel"}, `{"untrusted":true,"results":[` + otherChannel + `]}`},
		"channel": {channelTool, map[string]any{"channel": "@example_news"}, `{"untrusted":true,
			"channel":{"username":"example_news","url":"https://t.me/example_news","name":"Example News","about":"About Example News","subscribers":1500,"role":"creator"},
			"posts":[` + post20 + `,` + post19 + `]}`},
		"posts with words": {channelTool, map[string]any{"channel": "t.me/other_channel", "query": "public"}, `{"untrusted":true,
			"channel":{"username":"other_channel","url":"https://t.me/other_channel","name":"Other Channel","about":"About Other Channel","subscribers":90000},
			"posts":[{"id":30,"chat_id":"-1000000003004","own":false,"sent_at":"2026-12-01T09:30:00Z","text":"Public post","url":"https://t.me/other_channel/30"}]}`},
		"channel stats": {"telegram_get_channel_stats", map[string]any{"channel": "example_news", "graphs": []string{"mute", "growth", "mute"}}, `{
			"url":"https://t.me/example_news","from":"2026-12-01","to":"2026-12-08","followers":{"value":1500,"previous":1400},
			"views_per_post":{"value":1050,"previous":800},"shares_per_post":{"value":8,"previous":7},"reactions_per_post":{"value":17,"previous":20},
			"notifications_on_percent":40,"posts":[{"id":20,"url":"https://t.me/example_news/20","views":1200,"forwards":14,"reactions":35}],
			"graphs":[{"name":"growth","x":["2026-12-01","2026-12-02"],"series":[{"name":"Total followers","values":[120,340]}]}],
			"missing_graphs":{"mute":"Not enough data"}}`},
		"post stats": {"telegram_get_post_stats", map[string]any{"post": "https://t.me/example_news/20"}, `{
			"id":20,"url":"https://t.me/example_news/20","views":1200,"forwards":14,"reactions":35,"comments":2,
			"reactions_by_type":[{"emoji":"\ud83d\udc4d","count":30},{"emoji":"\ud83d\udd25","count":5}]}`},
		"folder": {chatsTool, map[string]any{"folder": "shared"}, `{"untrusted":true,"chats":[{` + exampleForum + `},{` + bookClub + `}]}`},
		"archive": {chatsTool, map[string]any{"archived": true}, `{"untrusted":true,"chats":[{"id":"1003","type":"bot","name":"Weather Bot","username":"weather_example_bot",
			"unread":0,"archived":true,"last_message":{"id":104,"chat_id":"1003","sender":{"id":"1003","type":"bot","name":"Weather Bot","username":"weather_example_bot"},
			"own":false,"sent_at":"2026-12-01T10:44:00Z","text":"Rain tomorrow"}}]}`},
		"unread": {chatsTool, map[string]any{"unread_only": true}, `{"untrusted":true,"chats":[
			{"id":"1002","type":"user","name":"Ada Example","username":"ada_example","unread":2,"pinned":true,"last_message":` + msg103 + `},
			{"id":"-1000000003002","type":"supergroup","name":"News talk","members":2,"unread":0,"marked_unread":true,"last_message":` + talk52 + `},{` + exampleForum + `}]}`},
		"chat": {chatTool, map[string]any{"chat": talk}, `{"untrusted":true,"chat":{"id":"-1000000003002","type":"supergroup","name":"News talk","members":2,
			"about":"About News talk","joined":true,"can_view_members":true}}`},
		"messages":           {messagesTool, map[string]any{"chat": "@ada_example"}, `{"untrusted":true,"messages":[` + msg103 + `,` + msg102 + `,` + msg101 + `]}`},
		"topic":              {messagesTool, map[string]any{"chat": forum, "topic": 10}, `{"untrusted":true,"messages":[` + forum12 + `,` + forum11 + `]}`},
		"post with comments": {messageTool, map[string]any{"chat": "https://t.me/example_news/20"}, `{"untrusted":true,"message":` + post20 + `,"replies":[` + talk52 + `,` + talk51 + `]}`},
		"private message":    {messageTool, map[string]any{"chat": friend, "message_id": 102}, `{"untrusted":true,"message":` + msg102 + `,"replies":[]}`},
		"search everywhere":  {searchMessagesTool, map[string]any{"query": "nine"}, `{"untrusted":true,"messages":[{"chat":{"type":"user","name":"Ada Example","username":"ada_example"},` + msg101[1:] + `]}`},
		"search in a chat":   {searchMessagesTool, map[string]any{"chat": talk, "from": "@ada_example", "since": "2026-12-01", "until": "2026-12-01"}, `{"untrusted":true,"messages":[` + talk51 + `]}`},
		"members": {membersTool, map[string]any{"chat": group}, `{"untrusted":true,"total":2,"members":[{"id":"1001","type":"user","name":"Olga Example","username":"olga_example","role":"creator"},
			{"id":"1002","type":"user","name":"Ada Example","username":"ada_example","joined_at":"2026-12-01T09:00:00Z"}]}`},
		"topics": {topicsTool, map[string]any{"chat": forum}, `{"untrusted":true,"topics":[{"id":1,"title":"General","created_at":"2026-12-01T09:00:00Z","unread":1,"last_message":` + forum13 + `},
			{"id":10,"title":"Help","created_at":"2026-12-01T09:00:00Z","unread":0,"last_message":` + forum12 + `}]}`},
		"topic by title": {topicsTool, map[string]any{"chat": forum, "query": "help"}, `{"untrusted":true,"topics":[
			{"id":10,"title":"Help","created_at":"2026-12-01T09:00:00Z","unread":0,"last_message":` + forum12 + `}]}`},
	} {
		t.Run(name, func(t *testing.T) { wantJSON(t, s, tc.tool, tc.args, tc.want) })
	}
}

func TestReadArgumentsThatAreRefused(t *testing.T) {
	_, s := toolHarness(t)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
		code string
		text string
	}{
		"folder that does not exist": {chatsTool, map[string]any{"folder": "Home"}, tools.CodeNotFound, `no chat folder "Home", only ["Work" "Shared"]`},
		"folder and archive":         {chatsTool, map[string]any{"folder": "Work", "archived": true}, tools.CodeInvalidArgument, "either"},
		"chat never seen":            {messagesTool, map[string]any{"chat": "424242"}, tools.CodeNotFound, "telegram_list_chats"},
		"no reference":               {chatTool, map[string]any{"chat": "a b"}, tools.CodeInvalidArgument, "is not a chat id, a username or a t.me link"},
		"invite link":                {chatTool, map[string]any{"chat": "https://t.me/+AAAA"}, tools.CodeInvalidArgument, "invite link"},
		"message without an id":      {messageTool, map[string]any{"chat": friend}, tools.CodeInvalidArgument, "message_id"},
		"missing message":            {messageTool, map[string]any{"chat": friend, "message_id": 5}, tools.CodeNotFound, ""},
		"sender without a chat":      {searchMessagesTool, map[string]any{"query": "x", "from": friend}, tools.CodeInvalidArgument, "need chat"},
		"empty search":               {searchMessagesTool, nil, tools.CodeInvalidArgument, "the query is empty"},
		"bad day":                    {searchMessagesTool, map[string]any{"query": "x", "since": "yesterday"}, tools.CodeInvalidArgument, "since"},
		"members of a user":          {membersTool, map[string]any{"chat": friend}, tools.CodeInvalidArgument, "no members"},
		"unknown graph":              {"telegram_get_channel_stats", map[string]any{"channel": "example_news", "graphs": []string{"likes"}}, tools.CodeInvalidArgument, ""},
		"stats of another channel":   {"telegram_get_channel_stats", map[string]any{"channel": "other_channel"}, tools.CodeUnavailable, "must administer"},
		"post without a number":      {"telegram_get_post_stats", map[string]any{"post": "https://t.me/example_news"}, tools.CodeInvalidArgument, "link of a post"},
	} {
		t.Run(name, func(t *testing.T) {
			if text := s.Refused(t, tc.tool, tc.args, tc.code); !strings.Contains(text, tc.text) {
				t.Errorf("error = %q, want %q in it", text, tc.text)
			}
		})
	}
}

func TestPages(t *testing.T) {
	_, s := toolHarness(t)
	for i := range 45 {
		var out Written
		s.Write(t, "telegram_send_message", map[string]any{"chat": friend, "text": fmt.Sprintf("message %d", i)}, &out)
	}
	args := map[string]any{"chat": friend}
	var ids []int
	for range 3 {
		var page messagesOut
		s.Read(t, messagesTool, args, &page)
		for _, m := range page.Messages {
			ids = append(ids, m.ID)
		}
		args["page_token"] = page.NextPageToken
	}
	if len(ids) != 48 || !slices.IsSortedFunc(ids, func(a, b int) int { return b - a }) || ids[47] != 101 || args["page_token"] != "" {
		t.Errorf("three pages hold %d messages %v, next token %q", len(ids), ids, args["page_token"])
	}

	var first messagesOut
	s.Read(t, messagesTool, map[string]any{"chat": friend}, &first)
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"another chat": {messagesTool, map[string]any{"chat": group, "page_token": first.NextPageToken}},
		"another tool": {messageTool, map[string]any{"chat": friend, "page_token": first.NextPageToken}},
		"no token":     {messagesTool, map[string]any{"chat": friend, "page_token": "x"}},
	} {
		if text := s.Refused(t, tc.tool, tc.args, tools.CodeInvalidArgument); !strings.Contains(text, "page_token") {
			t.Errorf("%s: error = %q", name, text)
		}
	}
}

func TestLongTextsAreCut(t *testing.T) {
	h, _ := toolHarness(t)
	h.a.limits.BodyCut = 10
	s := servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
	var out messageOut
	s.Read(t, messageTool, map[string]any{"chat": friend, "message_id": 102}, &out)
	if out.Message.Text != "Good, see " || !out.Message.TextTruncated {
		t.Errorf("message = %+v", out.Message)
	}
}

// A Client with the Toolset read and without dm learns nothing about a private
// chat, its members or its messages.
func TestTheReadToolsetShowsNoPrivateChat(t *testing.T) {
	h, s := toolHarness(t, toolsetRead)
	var names []string
	for _, tool := range h.a.Tools() {
		if tool.Toolset == toolsetRead {
			names = append(names, tool.Name)
		}
	}
	if want := []string{searchTool, channelTool, "telegram_get_channel_stats", "telegram_get_post_stats"}; !slices.Equal(names, want) {
		t.Fatalf("tools of the Toolset read = %v, want %v", names, want)
	}

	private := []string{"Ada", "ada_example", "Book club", "News talk", "Example Forum", "-2001", "3002", "3003"}
	wantNone := func(text string, allowed ...string) {
		t.Helper()
		for _, p := range private {
			if strings.Contains(text, p) && !slices.Contains(allowed, p) {
				t.Errorf("%q names %q", text, p)
			}
		}
	}
	// The fake Telegram finds the private groups too, among the known chats.
	for _, query := range []string{"talk", "forum", "ada", "book"} {
		var out searchOut
		s.Read(t, searchTool, map[string]any{"query": query}, &out)
		if len(out.Results) != 0 {
			t.Errorf("search %q = %+v", query, out.Results)
		}
	}
	for _, ref := range []string{
		friend, group, talk, forum, channel, " " + friend, "+1002", "https://t.me/c/3002", "https://t.me/c/3002/51", "t.me/c/3003/10/11",
		"https://t.me/c%2F3002/52", "https://t.me/%63/3002/52", "https://t.me/s/c%2F3002/52",
		"@ada_example", "https://t.me/ada_example/102", "@weather_example_bot",
	} {
		for tool, arg := range map[string]string{channelTool: "channel", "telegram_get_channel_stats": "channel", "telegram_get_post_stats": "post"} {
			code := tools.CodeInvalidArgument
			if strings.Contains(ref, "example") {
				code = tools.CodeUnavailable
			}
			var text string
			calls := h.fake.sentBy(func() { text = s.Refused(t, tool, map[string]any{arg: ref}, code) })
			wantNone(text)
			for _, method := range calls {
				if method != "users.getUsers" && method != "contacts.resolveUsername" {
					t.Errorf("%s %q sent %s", tool, ref, method)
				}
			}
			if code == tools.CodeInvalidArgument && len(calls) != 0 {
				t.Errorf("%s %q sent %v, want nothing", tool, ref, calls)
			}
		}
	}

	// A page token is not signed, so a changed one must not open another chat.
	forged := tools.EncodePageToken(pageToken{Tool: channelTool, Query: []string{talk, ""}, Cursor: "60"})
	s.Refused(t, channelTool, map[string]any{"channel": talk, "page_token": forged}, tools.CodeInvalidArgument)
}

// The Owner saved the name of a contact, and a Client without the Toolset dm
// must not see it.
func TestTheReadToolsetShowsNoNameOfAContact(t *testing.T) {
	h, s := toolHarness(t, toolsetRead)
	h.fake.Add(telegramtest.Message{ID: 21, Chat: telegramtest.ChannelID, ForwardedFrom: telegramtest.FriendID, Text: "From a contact"})
	h.fake.Add(telegramtest.Message{ID: 22, Chat: telegramtest.ChannelID, From: telegramtest.FriendID, Text: "By a contact"})
	h.fake.Add(telegramtest.Message{ID: 23, Chat: telegramtest.ChannelID, ForwardedFrom: telegramtest.BotID, Text: "From a bot"})
	for name, args := range map[string]map[string]any{
		"posts": {"channel": "@example_news"}, "search": {"channel": "@example_news", "query": "a"},
	} {
		var out channelOut
		s.Read(t, channelTool, args, &out)
		byID := map[int]Message{}
		for _, m := range out.Posts {
			byID[m.ID] = m
		}
		contact := Peer{ID: friend, Type: "user", Username: "ada_example"}
		if f := byID[21].ForwardedFrom; f == nil || f.Peer != contact {
			t.Errorf("%s: forwarded from %+v", name, f)
		}
		if p := byID[22].Sender; p == nil || *p != contact {
			t.Errorf("%s: sender %+v", name, p)
		}
		if f := byID[23].ForwardedFrom; f == nil || f.Name != "Weather Bot" {
			t.Errorf("%s: forwarded from %+v, want the name of the bot", name, f)
		}
	}

	h.fake.Handle("contacts.search", func(bin.Object) (bin.Encoder, error) {
		user := &tg.User{ID: telegramtest.FriendID, AccessHash: 7, FirstName: "Ada", LastName: "Example", Username: "ada_example", Contact: true}
		return &tg.ContactsFound{Results: []tg.PeerClass{&tg.PeerUser{UserID: user.ID}}, Users: []tg.UserClass{user}}, nil
	})
	wantJSON(t, s, searchTool, map[string]any{"query": "ada"}, `{"untrusted":true,"results":[{"id":"1002","type":"user","username":"ada_example"}]}`)
}

func TestDescriptionsWarnAboutUserText(t *testing.T) {
	for _, d := range []string{
		searchDescription, channelDescription, chatsDescription, chatDescription, messagesDescription, messageDescription,
		searchMessagesDescription, membersDescription, topicsDescription,
	} {
		if !strings.HasSuffix(d, untrustedNote) {
			t.Errorf("%q does not warn about the text of other people", d)
		}
	}
}

func TestEveryWriteNeedsAnApproval(t *testing.T) {
	h := newHarness(t)
	writes := map[string]string{}
	for _, tool := range h.a.Tools() {
		if tool.Write {
			writes[tool.Name] = tool.Toolset
			if !tool.NeedsApproval {
				t.Errorf("%s writes without an Approval", tool.Name)
			}
		}
	}
	want := map[string]string{
		"telegram_send_message": toolsetDM, "telegram_edit_message": toolsetDM, "telegram_delete_message": toolsetDM,
		"telegram_create_post": toolsetPublish, "telegram_edit_post": toolsetPublish, "telegram_delete_post": toolsetPublish,
		"telegram_update_profile": toolsetPublish,
	}
	if !maps.Equal(writes, want) {
		t.Errorf("writes = %v, want %v", writes, want)
	}
}

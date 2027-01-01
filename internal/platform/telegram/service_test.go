package telegram

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-telegram/telegramtest"

	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// codeChats are the chats whose content no tool shows.
var codeChats = map[string]int64{"Telegram": telegramtest.ServiceID, "Verification Codes": telegramtest.CodesID}

// addLoginCode puts a login code in the chat service, and forwards and quotes of
// it in other chats.
func addLoginCode(h *harness, service int64) {
	code := telegramtest.Message{
		Text: "Login code: " + telegramtest.LoginCode, Link: "https://example.com/" + telegramtest.LoginCode, File: telegramtest.LoginCode + ".pdf",
	}
	add := func(m telegramtest.Message) { h.fake.Add(m) }
	forward := func(id int, chat, from int64, topic int) {
		m := code
		m.ID, m.Chat, m.From, m.ForwardedFrom, m.Topic = id, chat, from, service, topic
		if topic != 0 {
			m.ReplyTo = topic
		}
		add(m)
	}
	quote := func(id int, chat int64, replyTo int, replyChat int64, topic int) {
		add(telegramtest.Message{
			ID: id, Chat: chat, From: telegramtest.FriendID, Text: "Is it yours?", ReplyTo: replyTo, ReplyChat: replyChat, Topic: topic,
			Quote: "code: " + telegramtest.LoginCode,
		})
	}
	inChat := code
	inChat.ID, inChat.Chat = 105, service
	add(inChat)

	forward(106, telegramtest.FriendID, telegramtest.FriendID, 0)
	forward(107, telegramtest.GroupID, telegramtest.SelfID, 0)
	quote(108, telegramtest.GroupID, 107, 0, 0)
	quote(109, telegramtest.GroupID, 105, service, 0)
	quote(110, telegramtest.GroupID, 99, 0, 0) // 99 does not exist any more
	quote(111, telegramtest.GroupID, 106, telegramtest.FriendID, 0)
	forward(53, telegramtest.DiscussionID, telegramtest.FriendID, 50)
	quote(54, telegramtest.DiscussionID, 53, 0, 50)
	forward(14, telegramtest.ForumID, telegramtest.FriendID, telegramtest.HelpTopic)
	quote(15, telegramtest.ForumID, 14, 0, telegramtest.HelpTopic)
	forward(21, telegramtest.ChannelID, 0, 0)
	quote(22, telegramtest.ChannelID, 21, 0, 0)

	// In Verification Codes, another service is the author of a message.
	saved := code
	saved.ID, saved.Chat, saved.From, saved.ForwardedFrom, saved.SavedFrom = 112, telegramtest.SelfID, telegramtest.SelfID, telegramtest.BotID, service
	add(saved)
}

func readText(t *testing.T, s *servertest.Session, tool string, args map[string]any) string {
	t.Helper()
	var out json.RawMessage
	s.Read(t, tool, args, &out)
	return string(out)
}

func TestNoToolShowsALoginCode(t *testing.T) {
	for chat, id := range codeChats {
		t.Run(chat, func(t *testing.T) {
			h, s := toolHarness(t)
			addLoginCode(h, id)
			service := fmt.Sprint(id)
			for name, tc := range map[string]struct {
				tool string
				args map[string]any
				// messages and quotes count the notes in the result.
				messages, quotes int
			}{
				"chat list":           {chatsTool, nil, 2, 4},
				"service chat":        {messagesTool, map[string]any{"chat": service}, 1, 0},
				"saved messages":      {messagesTool, map[string]any{"chat": fmt.Sprint(telegramtest.SelfID)}, 1, 0},
				"private chat":        {messagesTool, map[string]any{"chat": friend}, 1, 0},
				"group":               {messagesTool, map[string]any{"chat": group}, 1, 4},
				"supergroup":          {messagesTool, map[string]any{"chat": talk}, 1, 1},
				"topic":               {messagesTool, map[string]any{"chat": forum, "topic": 10}, 1, 1},
				"message":             {messageTool, map[string]any{"chat": service, "message_id": 105}, 1, 0},
				"forward":             {messageTool, map[string]any{"chat": group, "message_id": 107}, 1, 0},
				"quote":               {messageTool, map[string]any{"chat": group, "message_id": 108}, 0, 1},
				"quote of the chat":   {messageTool, map[string]any{"chat": group, "message_id": 109}, 0, 1},
				"quote of no message": {messageTool, map[string]any{"chat": group, "message_id": 110}, 0, 1},
				"quote across chats":  {messageTool, map[string]any{"chat": group, "message_id": 111}, 0, 1},
				"comments":            {messageTool, map[string]any{"chat": "https://t.me/example_news/20"}, 1, 1},
				"topics":              {topicsTool, map[string]any{"chat": forum}, 0, 1},
				"channel":             {channelTool, map[string]any{"channel": "@example_news"}, 1, 1},
			} {
				t.Run(name, func(t *testing.T) {
					text := readText(t, s, tc.tool, tc.args)
					if strings.Contains(text, telegramtest.LoginCode) {
						t.Errorf("the result shows the code: %s", text)
					}
					messages := strings.Count(text, `"text":"`+codeNote+`"`)
					quotes := strings.Count(text, `"quote":"`+codeNote+`"`) + strings.Count(text, `"quote":"`+originNote+`"`)
					if messages != tc.messages || quotes != tc.quotes {
						t.Errorf("%d messages and %d quotes with a note, want %d and %d: %s", messages, quotes, tc.messages, tc.quotes, text)
					}
				})
			}
		})
	}
}

func TestAnApprovalShowsNoLoginCode(t *testing.T) {
	for chat, id := range codeChats {
		t.Run(chat, func(t *testing.T) {
			h, s := toolHarness(t, toolsetDM)
			addLoginCode(h, id)
			for name, tc := range map[string]struct {
				tool string
				args map[string]any
			}{
				"reply":  {"telegram_send_message", map[string]any{"chat": group, "text": "Ok", "reply_to": 107}},
				"edit":   {"telegram_edit_message", map[string]any{"chat": group, "message_id": 107, "text": "Ok"}},
				"delete": {"telegram_delete_message", map[string]any{"chat": group, "message_id": 107}},
			} {
				t.Run(name, func(t *testing.T) {
					h, s := h, s
					if name != "reply" {
						h, s = toolHarness(t, toolsetDM)
						addLoginCode(h, id)
					}
					var out Written
					if asked := s.Write(t, tc.tool, tc.args, &out); strings.Contains(asked, telegramtest.LoginCode) || !strings.Contains(asked, "> "+codeNote) {
						t.Errorf("the Owner saw %q", asked)
					}
				})
			}
		})
	}
}

// A search answers as if the hidden messages did not exist, down to the page
// tokens: every difference would confirm the words of the query.
func TestASearchDoesNotConfirmALoginCode(t *testing.T) {
	results := func(t *testing.T, service int64) map[string]string {
		h, s := toolHarness(t)
		// Each step has its own ids, because the date of a message follows from its
		// id. Some hidden messages are newer than every other hit and some older.
		code := "Number figure " + telegramtest.LoginCode
		for step := 15; step < 75; step++ {
			id := 10 * step
			if n := step - 20; n >= 0 && n < 45 {
				h.fake.Add(telegramtest.Message{ID: id, Chat: telegramtest.GroupID, From: telegramtest.FriendID, Text: fmt.Sprint("Number ", n)})
				h.fake.Add(telegramtest.Message{ID: id + 1, Chat: telegramtest.ChannelID, Text: fmt.Sprint("Number ", n)})
				if n < 20 {
					h.fake.Add(telegramtest.Message{ID: id + 2, Chat: telegramtest.DiscussionID, From: telegramtest.FriendID, Text: fmt.Sprint("Figure ", n)})
				}
			}
			if service != 0 {
				h.fake.Add(telegramtest.Message{ID: id + 3, Chat: service, Text: code})
				h.fake.Add(telegramtest.Message{ID: id + 4, Chat: telegramtest.GroupID, From: telegramtest.FriendID, ForwardedFrom: service, Text: code})
				h.fake.Add(telegramtest.Message{ID: id + 5, Chat: telegramtest.ChannelID, ForwardedFrom: service, Text: code})
				h.fake.Add(telegramtest.Message{ID: id + 6, Chat: telegramtest.DiscussionID, From: telegramtest.FriendID, ForwardedFrom: service, Text: code})
				h.fake.Add(telegramtest.Message{ID: id + 7, Chat: telegramtest.GroupID, From: telegramtest.FriendID, Text: "Number", ReplyTo: id + 4, Quote: code})
			}
		}
		out := map[string]string{}
		for _, query := range []string{telegramtest.LoginCode, "number", "figure"} {
			for _, search := range []struct {
				tool string
				args map[string]any
			}{
				{searchMessagesTool, map[string]any{"query": query}},
				{searchMessagesTool, map[string]any{"query": query, "chat": group}},
				{searchMessagesTool, map[string]any{"query": query, "chat": talk}},
				{searchMessagesTool, map[string]any{"query": query, "chat": fmt.Sprint(telegramtest.ServiceID)}},
				{searchMessagesTool, map[string]any{"query": query, "chat": fmt.Sprint(telegramtest.CodesID)}},
				{searchMessagesTool, map[string]any{"query": query, "chat": group, "from": friend}},
				{channelTool, map[string]any{"channel": "@example_news", "query": query}},
			} {
				key := fmt.Sprint(search.tool, search.args)
				for page := 0; page == 0 || search.args["page_token"] != nil; page++ {
					h.clock.Advance(time.Minute)
					text := readText(t, s, search.tool, search.args)
					out[fmt.Sprint(key, page)] = text
					var next struct {
						Token string `json:"next_page_token"`
					}
					if err := json.Unmarshal([]byte(text), &next); err != nil {
						t.Fatal(err)
					}
					delete(search.args, "page_token")
					if next.Token != "" {
						search.args["page_token"] = next.Token
					}
				}
			}
		}
		return out
	}
	want := results(t, 0)
	for chat, id := range codeChats {
		t.Run(chat, func(t *testing.T) {
			got := results(t, id)
			if len(want) != len(got) {
				t.Errorf("%d pages with hidden messages, %d without", len(got), len(want))
			}
			for key, text := range want {
				if got[key] != text {
					t.Errorf("%s = %s\nwithout hidden messages %s", key, got[key], text)
				}
			}
		})
	}
}

func TestAnOrdinaryQuoteStays(t *testing.T) {
	h, s := toolHarness(t)
	h.fake.Add(telegramtest.Message{ID: 105, Chat: telegramtest.GroupID, From: telegramtest.FriendID, Text: "Which list?", ReplyTo: 91, Quote: "the list"})
	var page messagesOut
	s.Read(t, messagesTool, map[string]any{"chat": group}, &page)
	if r := page.Messages[0].ReplyTo; r == nil || r.Quote != "the list" {
		t.Errorf("reply = %+v", r)
	}
	// The quoted message is not among the results, so the tool reads it.
	s.Read(t, searchMessagesTool, map[string]any{"query": "which"}, &page)
	if len(page.Messages) != 1 || page.Messages[0].ReplyTo.Quote != "the list" {
		t.Errorf("search = %+v", page.Messages)
	}
	// An error of the lookup must not pass for a message that does not exist.
	h.fake.Fail("messages.getMessages", 500, "FAKE_ERROR")
	s.Refused(t, searchMessagesTool, map[string]any{"query": "which"}, tools.CodeUpstream)
}

package reddit

import (
	"fmt"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// The account of the token that reddittest mints is t2_1w72.
const (
	chatSync = "/_matrix/client/r0/sync"
	chatRoom = "/_matrix/client/r0/rooms/!direct:reddit.com"
)

func chatMember(id, name, membership string) string {
	return fmt.Sprintf(`{"type":"m.room.member","event_id":"$m-%[1]s","sender":"@%[1]s:reddit.com","state_key":"@%[1]s:reddit.com","origin_server_ts":1000,
		"content":{"membership":%[3]q},"unsigned":{"m.relations":{"com.reddit.profile":{"username":%[2]q}}}}`, id, name, membership)
}

func chatText(id, sender, body string, ts int) string {
	return fmt.Sprintf(`{"type":"m.room.message","event_id":%q,"sender":"@%s:reddit.com","origin_server_ts":%d,"content":{"msgtype":"m.text","body":%q}}`, id, sender, ts, body)
}

func chatRooms() string {
	return `{"rooms":{"join":{"!direct:reddit.com":{
		"summary":{"m.heroes":["@t2_peer:reddit.com"],"m.joined_member_count":2},
		"state":{"events":[` + chatMember("t2_peer", "alice", "join") + `,` + chatMember("t2_1w72", "JDoe42", "join") + `]},
		"timeline":{"events":[` + chatText("$1", "t2_1w72", "hello", 5000) + `]},
		"unread_notifications":{"notification_count":3}}},
	"invite":{"!invite:reddit.com":{"invite_state":{"events":[` + chatMember("t2_new", "bob", "join") + `]}}},
	"peek":{"!invite:reddit.com":{"summary":{"m.joined_member_count":1,"m.invited_member_count":1},
		"timeline":{"events":[` + chatText("$2", "t2_new", "may I?", 7000) + `]}}}}}`
}

func TestListConversations(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetChat("GET", chatSync, reddittest.Response{Body: chatRooms()})
	var out conversationsOut
	s.Read(t, "reddit_list_conversations", nil, &out)
	if len(out.Conversations) != 2 || !out.Untrusted || out.NextPageToken != "" {
		t.Fatalf("result = %+v", out)
	}
	request, direct := out.Conversations[0], out.Conversations[1]
	if !request.Request || request.LastMessage.Sender != "bob" || request.LastMessage.Text != "may I?" {
		t.Errorf("request = %+v", request)
	}
	if direct.ID != "!direct:reddit.com" || direct.Unread != 3 || direct.Request || strings.Join(direct.Participants, ",") != "alice" ||
		*direct.LastMessage != (ChatMessage{ID: "$1", Sender: "JDoe42", Own: true, SentAt: "1970-01-01T00:00:05Z", Kind: "text", Text: "hello"}) {
		t.Errorf("chat = %+v, last message %+v", direct, direct.LastMessage)
	}
}

func TestListConversationsPages(t *testing.T) {
	h, s := publishHarness(t)
	var rooms []string
	for i := range conversationsPage + 1 {
		rooms = append(rooms, fmt.Sprintf(`"!r%d:reddit.com":{"state":{"events":[%s]},"timeline":{"events":[%s]}}`,
			i, chatMember("t2_peer", "alice", "join"), chatText("$1", "t2_peer", "x", 1000+i)))
	}
	h.fake.SetChat("GET", chatSync, reddittest.Response{Body: `{"rooms":{"join":{` + strings.Join(rooms, ",") + `}}}`})
	var first, second conversationsOut
	s.Read(t, "reddit_list_conversations", nil, &first)
	s.Read(t, "reddit_list_conversations", map[string]any{"page_token": first.NextPageToken}, &second)
	if len(first.Conversations) != conversationsPage || len(second.Conversations) != 1 || second.Conversations[0].ID != "!r0:reddit.com" || second.NextPageToken != "" {
		t.Errorf("pages of %d and %d conversations, then token %q", len(first.Conversations), len(second.Conversations), second.NextPageToken)
	}
}

func TestGetMessages(t *testing.T) {
	h, s := publishHarness(t)
	h.a.limits.BodyCut = 5
	h.fake.SetChat("GET", chatRoom+"/messages", reddittest.Response{Body: `{"chunk":[` + chatText("$2", "t2_peer", "long text", 9000) + `,` + chatText("$1", "t2_1w72", "hello", 5000) + `],
		"state":[` + chatMember("t2_peer", "alice", "join") + `,` + chatMember("t2_1w72", "JDoe42", "join") + `],"end":"older"}`})
	var out messagesOut
	s.Read(t, "reddit_get_messages", map[string]any{"conversation_id": "!direct:reddit.com"}, &out)
	if len(out.Messages) != 2 || out.Messages[0] != (ChatMessage{ID: "$2", Sender: "alice", SentAt: "1970-01-01T00:00:09Z", Kind: "text", Text: "long ", TextTruncated: true}) || !out.Untrusted {
		t.Errorf("messages = %+v", out)
	}
	h.fake.SetChat("GET", chatRoom+"/messages", reddittest.Response{Body: `{"chunk":[],"end":"older"}`})
	var last messagesOut
	s.Read(t, "reddit_get_messages", map[string]any{"conversation_id": "!direct:reddit.com", "page_token": out.NextPageToken}, &last)
	if len(last.Messages) != 0 || last.NextPageToken != "" {
		t.Errorf("last page = %+v", last)
	}
	s.Refused(t, "reddit_get_messages", map[string]any{"conversation_id": "!other:reddit.com", "page_token": out.NextPageToken}, tools.CodeInvalidArgument)
	s.Refused(t, "reddit_get_messages", map[string]any{"conversation_id": "alice"}, tools.CodeInvalidArgument)
	s.Refused(t, "reddit_get_messages", map[string]any{"conversation_id": "!other:reddit.com"}, tools.CodeNotFound)
}

func TestSendMessageInAConversation(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetChat("GET", chatSync, reddittest.Response{Body: chatRooms()})
	h.fake.SetChat("PUT", chatRoom+"/send/m.room.message", reddittest.Response{Body: `{"event_id":"$new"}`})
	var out Sent
	asked := s.Write(t, "reddit_send_message", map[string]any{"conversation_id": "!direct:reddit.com", "text": "hi there"}, &out)
	if asked != "reddit/JDoe42: message to u/alice\n\nhi there" {
		t.Errorf("the Owner saw %q", asked)
	}
	if out != (Sent{ConversationID: "!direct:reddit.com", MessageID: "$new"}) || h.fake.ChatBody() != `{"msgtype":"m.text","body":"hi there"}` {
		t.Errorf("result = %+v, sent %s", out, h.fake.ChatBody())
	}
	s.Refused(t, "reddit_send_message", map[string]any{"conversation_id": "!invite:reddit.com", "text": "x"}, tools.CodeUnavailable)
	s.Refused(t, "reddit_send_message", map[string]any{"conversation_id": "!none:reddit.com", "text": "x"}, tools.CodeNotFound)
}

func TestSendMessageNamesTheSendersOfATitledChat(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetChat("GET", chatSync, reddittest.Response{Body: `{"rooms":{"join":{"!direct:reddit.com":{"summary":{"m.joined_member_count":3},
		"state":{"events":[{"type":"m.room.name","state_key":"","content":{"name":"Hello"}},` + chatMember("t2_1w72", "JDoe42", "join") + `]},"timeline":{"events":[` + chatText("$1", "t2_1w72", "x", 1) + `]}}}}}`})
	h.fake.SetChat("GET", chatRoom+"/messages", reddittest.Response{Body: `{"chunk":[` + chatText("$2", "t2_peer", "a", 2) + `,` + chatText("$1", "t2_1w72", "x", 1) + `],
		"state":[` + chatMember("t2_peer", "alice", "join") + `,` + chatMember("t2_1w72", "JDoe42", "join") + `]}`})
	h.fake.SetChat("PUT", chatRoom+"/send/m.room.message", reddittest.Response{Body: `{"event_id":"$new"}`})
	asked := s.Write(t, "reddit_send_message", map[string]any{"conversation_id": "!direct:reddit.com", "text": "hi"}, new(Sent))
	if asked != "reddit/JDoe42: message to u/alice (3 members) in the chat \"Hello\"\n\nhi" {
		t.Errorf("the Owner saw %q", asked)
	}
}

func TestSendMessageToAUser(t *testing.T) {
	h, s := publishHarness(t)
	const who = `{"data":{"redditorInfoByName":{"__typename":"Redditor","id":"t2_peer","isAcceptingChats":true}}}`
	h.fake.SetOperation("QueryUserMessagingDataByName", reddittest.Response{Body: who})
	h.fake.SetOperation("SendMessageToUser", reddittest.Response{Body: `{"data":{"sendDirectChatToRedditor":{"ok":true}}}`})
	asked := s.Write(t, "reddit_send_message", map[string]any{"to": "u/alice", "subject": "Hello", "text": "hi there"}, new(Sent))
	wantText(t, asked, "u/alice", "Subject: \"Hello\"", "hi there")
	wantInput(t, h, "SendMessageToUser", `{"subject":"Hello","body":"hi there","redditorId":"t2_peer"}`)

	for name, args := range map[string]map[string]any{
		"no recipient":            {"text": "x"},
		"two recipients":          {"to": "alice", "conversation_id": "!direct:reddit.com", "text": "x"},
		"new chat, no subject":    {"to": "alice", "text": "x"},
		"subject in an old chat":  {"conversation_id": "!direct:reddit.com", "subject": "s", "text": "x"},
		"blank text":              {"to": "alice", "subject": "s", "text": " "},
		"conversation id no room": {"conversation_id": "alice", "text": "x"},
	} {
		t.Run(name, func(t *testing.T) { s.Refused(t, "reddit_send_message", args, tools.CodeInvalidArgument) })
	}
	h.fake.SetOperation("QueryUserMessagingDataByName", reddittest.Response{Body: strings.Replace(who, "true", "false", 1)})
	s.Refused(t, "reddit_send_message", map[string]any{"to": "alice", "subject": "s", "text": "x"}, tools.CodeUnavailable)
}

func TestUpdateProfile(t *testing.T) {
	h, s := publishHarness(t)
	h.fake.SetOperation("ProfileDetailsByName", reddittest.Response{Body: `{"data":{"profileByName":{"__typename":"Profile","id":"t5_me","title":"Jane","publicDescriptionText":"old about"}}}`})
	h.fake.SetOperation("UpdateSubredditSettings", reddittest.Response{Body: `{"data":{"updateSubredditSettings":{"ok":true,"subreddit":{"id":"t5_me","title":"Jane","publicDescriptionText":""}}}}`})
	var out updateProfileOut
	asked := s.Write(t, "reddit_update_profile", map[string]any{"about": ""}, &out)
	wantText(t, asked, "About, now:\n> old about", "About, new:\n(empty)")
	if strings.Contains(asked, "Display name") || out != (updateProfileOut{DisplayName: "Jane"}) {
		t.Errorf("the Owner saw %q, result %+v", asked, out)
	}
	wantInput(t, h, "UpdateSubredditSettings", `{"subredditId":"t5_me","publicDescription":""}`)
	s.Refused(t, "reddit_update_profile", nil, tools.CodeInvalidArgument)
}

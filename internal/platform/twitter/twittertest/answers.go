package twittertest

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// M is a JSON object.
type M = map[string]any

// Data answers with v at the dotted path below "data".
func Data(path string, v any) Reply {
	for _, name := range slices.Backward(strings.Split(path, ".")) {
		v = M{name: v}
	}
	return Reply{Body: encode(M{"data": v})}
}

// Failure answers with one error of X.
func Failure(status, code int, message string) Reply {
	return Reply{Status: status, Body: encode(M{"errors": []M{{"code": code, "message": message}}})}
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// User is a reference to a user. Each of edits replaces a field of it.
func User(id, handle, name string, edits ...M) M {
	return entity("User", id, M{
		"core":                M{"name": name, "screen_name": handle, "created_at_ms": 1500000000000},
		"relationship_counts": M{"followers": "10", "following": 2},
		"tweet_counts":        M{"tweets": 3},
	}, edits)
}

// Post is a reference to a post of 2026-09-21. Each of edits replaces a field of
// it.
func Post(id string, author M, text string, edits ...M) M {
	return entity("Tweet", id, M{
		"core":    M{"user_results": author},
		"details": M{"full_text": text, "created_at_ms": 1790000000000},
		"counts":  M{"favorite_count": 3, "reply_count": 2, "retweet_count": 1, "quote_count": 0, "bookmark_count": "4"},
		"views":   M{"count": "120"},
	}, edits)
}

func entity(typename, id string, result M, edits []M) M {
	result["__typename"], result["rest_id"] = typename, id
	for _, edit := range edits {
		maps.Copy(result, edit)
	}
	return M{"rest_id": id, "result": result}
}

// PostEntry is the timeline entry of a post.
func PostEntry(post M) M {
	return M{"entry_id": fmt.Sprintf("tweet-%s", post["rest_id"]), "content": M{
		"__typename": "TimelineTimelineItem", "itemContent": M{"__typename": "TimelineTweet", "tweet_results": post},
	}}
}

// UserEntry is the timeline entry of a user.
func UserEntry(user M) M {
	return M{"entry_id": fmt.Sprintf("user-%s", user["rest_id"]), "content": M{
		"__typename": "TimelineTimelineItem", "itemContent": M{"__typename": "TimelineUser", "user_results": user},
	}}
}

// Timeline is a page of entries. next is the cursor of the page after it, empty
// for none.
func Timeline(next string, entries ...M) M {
	if next != "" {
		entries = append(entries, M{"entry_id": "cursor-bottom", "content": M{
			"__typename": "TimelineTimelineCursor", "cursor_type": "Bottom", "value": next,
		}})
	}
	return M{"instructions": []M{{"__typename": "TimelineAddEntries", "entries": entries}}}
}

// Message is an encoded event of XChat with a readable message. seq is its id.
func Message(seq, sender, text string) string {
	contents := structure(field{1, structure(field{1, structure(field{1, text})})})
	return event(seq, sender, structure(field{100, string(contents)}))
}

// EncryptedMessage is an encoded event of XChat with a message that only the
// keys of the chat open.
func EncryptedMessage(seq, sender string) string {
	return event(seq, sender, structure(field{100, "\x99ciphertext"}, field{101, "1700"}))
}

func event(seq, sender string, message []byte) string {
	return base64.StdEncoding.EncodeToString(structure(
		field{1, seq}, field{2, "uuid-" + seq}, field{3, sender}, field{4, "1:2"},
		field{6, "1790000000000"}, field{7, structure(field{1, message})},
	))
}

// field is a field of a Thrift struct. A []byte value is an encoded struct.
type field struct {
	id    uint16
	value any
}

func structure(fields ...field) []byte {
	const typeString, typeStruct = 11, 12
	var b []byte
	for _, f := range fields {
		switch v := f.value.(type) {
		case string:
			b = binary.BigEndian.AppendUint16(append(b, typeString), f.id)
			b = append(binary.BigEndian.AppendUint32(b, uint32(len(v))), v...)
		case []byte:
			b = binary.BigEndian.AppendUint16(append(b, typeStruct), f.id)
			b = append(b, v...)
		}
	}
	return append(b, 0)
}

// Chat is a chat of the inbox with its last message, which Message or
// EncryptedMessage made. An empty last stands for no message.
func Chat(id, last string, members ...M) M {
	kind := "XChatDirectConversationDetail"
	if strings.HasPrefix(id, "g") {
		kind = "XChatGroupConversationDetail"
	}
	events := []string{}
	if last != "" {
		events = append(events, last)
	}
	return M{"conversation_detail": M{
		"__typename": kind, "conversation_id": id, "group_metadata": M{"group_name": "Team"}, "participants_results": members,
	}, "latest_message_events": events}
}

// Inbox is a page of chats. more tells that another page follows.
func Inbox(more bool, chats ...M) M {
	cursor := M{"inbox_exhausted": true}
	if more {
		cursor = M{"cursor_id": "c1", "graph_snapshot_id": "s1"}
	}
	return M{"inboxCursor": cursor, "items": chats}
}

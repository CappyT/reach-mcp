package linkedin

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	golinkedin "github.com/CappyT/go-linkedin"
	"github.com/CappyT/go-linkedin/messaging"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/profile"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	conversationsTool = "linkedin_list_conversations"
	messagesTool      = "linkedin_get_messages"
	toolsetDM         = "dm"

	folderInbox    = "inbox"
	folderRequests = "requests"
	folderArchive  = "archive"
	folderSpam     = "spam"

	// messagingPage is the page size of conversations and messages.
	messagingPage = 20
)

var folders = map[string]messaging.Category{
	folderInbox:    messaging.Inbox,
	folderRequests: messaging.MessageRequests,
	folderArchive:  messaging.Archive,
	folderSpam:     messaging.Spam,
}

// Conversation is one private conversation.
type Conversation struct {
	ID           string       `json:"id"`
	Title        string       `json:"title,omitempty"`
	Participants []Author     `json:"participants"`
	Group        bool         `json:"group,omitzero"`
	Unread       int          `json:"unread"`
	Request      bool         `json:"request,omitzero"`
	LastActivity string       `json:"last_activity,omitempty"`
	LastMessage  *ChatMessage `json:"last_message,omitempty"`
}

// ChatMessage is one message of a conversation.
type ChatMessage struct {
	ID            string       `json:"id"`
	Sender        string       `json:"sender,omitempty"`
	Own           bool         `json:"own"`
	SentAt        string       `json:"sent_at,omitempty"`
	Subject       string       `json:"subject,omitempty"`
	Text          string       `json:"text,omitempty"`
	TextTruncated bool         `json:"text_truncated,omitzero"`
	Edited        bool         `json:"edited,omitzero"`
	Deleted       bool         `json:"deleted,omitzero"`
	System        bool         `json:"system,omitzero"`
	Attachments   []Attachment `json:"attachments,omitempty"`
}

// Attachment is what a message carries next to its text.
type Attachment struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
	URN  string `json:"urn,omitempty"`
	Text string `json:"text,omitempty"`
}

func newConversation(in messaging.Conversation, bodyCut int) Conversation {
	out := Conversation{
		ID: in.URN, Title: in.Title, Participants: []Author{}, Group: in.Group, Unread: in.Unread,
		Request: isRequest(in), LastActivity: tools.TimeString(in.LastActivity),
	}
	for _, p := range in.Participants {
		out.Participants = append(out.Participants, newAuthor(p))
	}
	if in.LastMessage != nil {
		out.LastMessage = new(newChatMessage(*in.LastMessage, bodyCut))
	}
	return out
}

func isRequest(c messaging.Conversation) bool {
	return slices.Contains(c.Categories, messaging.MessageRequests)
}

func newChatMessage(m messaging.Message, bodyCut int) ChatMessage {
	out := ChatMessage{
		ID: m.URN, Sender: m.Sender.Name, Own: m.FromViewer, SentAt: tools.TimeString(m.SentAt), Subject: m.Subject,
		Edited: m.Edited, Deleted: m.Recalled, System: m.System,
	}
	out.Text, out.TextTruncated = tools.Cut(m.Text, bodyCut)
	for _, a := range m.Attachments {
		text, _ := tools.Cut(a.Text, bodyCut)
		out.Attachments = append(out.Attachments, Attachment{Kind: a.Kind, Name: a.Name, URL: a.URL, URN: a.URN, Text: text})
	}
	return out
}

// messages runs fn on the messaging client of the Account.
func (c *call) messages(ctx context.Context, op string, fn func(ctx context.Context, m *messaging.Client) error) error {
	return c.doSession(ctx, op, func(ctx context.Context, sess *golinkedin.Session) error {
		m := messaging.New(sess.Voyager(), sess.GQL())
		m.MemberID = sess.MemberID
		return fn(ctx, m)
	})
}

type conversationsIn struct {
	Common
	Folder    string `json:"folder,omitempty" jsonschema:"which conversations to list; default inbox"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type conversationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Conversations []Conversation `json:"conversations"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

func (a *Adapter) conversationsTool() server.Tool {
	return addToolIn(a, toolsetDM, conversationsTool, conversationsDescription,
		map[string][]any{"folder": {folderInbox, folderRequests, folderArchive, folderSpam}}, listConversations)
}

func listConversations(ctx context.Context, c *call, in conversationsIn) (conversationsOut, error) {
	folder := cmp.Or(in.Folder, folderInbox)
	tok, err := readPageToken(in.PageToken, conversationsTool, folder)
	if err != nil {
		return conversationsOut{}, err
	}
	page, err := c.conversations(ctx, folders[folder], tok.Token)
	if err != nil {
		return conversationsOut{}, err
	}
	out := conversationsOut{Untrusted: true, Conversations: []Conversation{}, NextPageToken: tok.at(page.Next)}
	for _, conv := range page.Conversations {
		out.Conversations = append(out.Conversations, newConversation(conv, c.a.limits.BodyCut))
	}
	return out, nil
}

func (c *call) conversations(ctx context.Context, category messaging.Category, cursor string) (*messaging.ConversationPage, error) {
	var page *messaging.ConversationPage
	err := c.messages(ctx, "messaging.Conversations", func(ctx context.Context, m *messaging.Client) (err error) {
		page, err = m.Conversations(ctx, messaging.ConversationOptions{Count: messagingPage, Cursor: cursor, Category: category})
		return err
	})
	return page, err
}

type messagesIn struct {
	Common
	ConversationID string `json:"conversation_id" jsonschema:"id from linkedin_list_conversations"`
	PageToken      string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments, for older messages"`
}

type messagesOut struct {
	Untrusted     bool          `json:"untrusted"`
	Messages      []ChatMessage `json:"messages"`
	NextPageToken string        `json:"next_page_token,omitempty"`
}

func (a *Adapter) messagesTool() server.Tool {
	return addToolIn(a, toolsetDM, messagesTool, messagesDescription, nil, getMessages)
}

func getMessages(ctx context.Context, c *call, in messagesIn) (messagesOut, error) {
	if err := c.checkConversation(ctx, in.ConversationID); err != nil {
		return messagesOut{}, err
	}
	tok, err := readPageToken(in.PageToken, messagesTool, in.ConversationID)
	if err != nil {
		return messagesOut{}, err
	}
	page, err := c.messagePage(ctx, in.ConversationID, tok.Token)
	if err != nil {
		return messagesOut{}, err
	}
	out := messagesOut{Untrusted: true, Messages: []ChatMessage{}, NextPageToken: tok.at(page.Next)}
	for _, m := range slices.Backward(page.Messages) {
		out.Messages = append(out.Messages, newChatMessage(m, c.a.limits.BodyCut))
	}
	return out, nil
}

func (c *call) messagePage(ctx context.Context, conversation, cursor string) (*messaging.MessagePage, error) {
	var page *messaging.MessagePage
	err := c.messages(ctx, "messaging.Messages", func(ctx context.Context, m *messaging.Client) (err error) {
		page, err = m.Messages(ctx, conversation, messaging.MessageOptions{Count: messagingPage, Cursor: cursor})
		return err
	})
	return page, err
}

// checkConversation refuses an id that is no conversation in the mailbox of the
// Account.
func (c *call) checkConversation(ctx context.Context, id string) error {
	own, err := c.member(ctx, "")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(id, "urn:li:msg_conversation:(urn:li:fsd_profile:"+own+",") || !strings.HasSuffix(id, ")") {
		return tools.Invalid(fmt.Sprintf("conversation_id is not an id that %s gives for account %q", conversationsTool, c.account))
	}
	return nil
}

type sendMessageIn struct {
	Common
	ConversationID string `json:"conversation_id,omitempty" jsonschema:"id from linkedin_list_conversations"`
	To             string `json:"to,omitempty" jsonschema:"public id, profile URL or profile_id of the receiver, in place of conversation_id"`
	Text           string `json:"text" jsonschema:"the message"`
}

// Sent names the message that a send tool sent.
type Sent struct {
	ConversationID string `json:"conversation_id,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
}

func (a *Adapter) sendMessageTool() server.Tool {
	return addWriteTool(a, server.ToolSpec{
		Name: "linkedin_send_message", Description: sendMessageDescription, Toolset: toolsetDM,
	}, describeMessage, sendMessage)
}

func describeMessage(ctx context.Context, c *call, in sendMessageIn) (string, pin, error) {
	if strings.TrimSpace(in.Text) == "" {
		return "", pin{}, tools.Invalid("text is empty")
	}
	if (in.ConversationID == "") == (in.To == "") {
		return "", pin{}, tools.Invalid("give either conversation_id or to")
	}
	var receiver string
	target := pin{Conversation: in.ConversationID}
	if in.To != "" {
		p, err := c.receiver(ctx, in.To)
		if err != nil {
			return "", pin{}, err
		}
		receiver, target.Member = person(p.Name(), p.URL), p.ID
	} else {
		var err error
		if receiver, err = c.members(ctx, in.ConversationID); err != nil {
			return "", pin{}, err
		}
	}
	return fmt.Sprintf("message to %s\n\n%s", receiver, in.Text), target, nil
}

// members names who reads the conversation id. LinkedIn has no read of one
// conversation, so members looks at the first pages and then at the senders.
func (c *call) members(ctx context.Context, id string) (string, error) {
	if err := c.checkConversation(ctx, id); err != nil {
		return "", err
	}
	for _, category := range []messaging.Category{messaging.Inbox, messaging.MessageRequests} {
		page, err := c.conversations(ctx, category, "")
		if err != nil {
			return "", err
		}
		i := slices.IndexFunc(page.Conversations, func(conv messaging.Conversation) bool { return conv.URN == id })
		if i < 0 {
			continue
		}
		conv := page.Conversations[i]
		if category == messaging.MessageRequests || isRequest(conv) {
			return "", &tools.Error{Code: tools.CodeUnavailable, Msg: "this conversation is a request: the Owner must accept it on LinkedIn before an answer"}
		}
		if who := names(conv.Participants); who != "" {
			if conv.Title != "" {
				who += fmt.Sprintf(" in the conversation %q", conv.Title)
			}
			return who, nil
		}
	}
	page, err := c.messagePage(ctx, id, "")
	if err != nil {
		return "", err
	}
	var senders []model.Actor
	for _, m := range page.Messages {
		if !m.FromViewer && m.Sender.Name != "" && !slices.ContainsFunc(senders, func(a model.Actor) bool { return a.URN == m.Sender.URN }) {
			senders = append(senders, m.Sender)
		}
	}
	if len(senders) == 0 {
		return "", &tools.Error{Code: tools.CodeUnavailable, Msg: "linkedin does not name the members of this conversation: use to in place of conversation_id"}
	}
	return "the conversation with " + names(senders), nil
}

func names(actors []model.Actor) string {
	var out []string
	for _, a := range actors {
		out = append(out, person(a.Name, a.URL))
	}
	return strings.Join(out, ", ")
}

// person names a member for an Approval. The quotes show where a name ends that
// another person chose.
func person(name, url string) string {
	switch {
	case name == "":
		return cmp.Or(url, "an unnamed member")
	case url == "":
		return strconv.Quote(name)
	}
	return fmt.Sprintf("%q (%s)", name, url)
}

func (c *call) receiver(ctx context.Context, ref string) (*profile.Profile, error) {
	member, err := c.member(ctx, ref)
	if err != nil {
		return nil, err
	}
	p, err := c.profile(ctx, member)
	if err != nil {
		return nil, err
	}
	own, err := c.member(ctx, "")
	if err != nil {
		return nil, err
	}
	if p.ID == own {
		return nil, tools.Invalid("to is the Account itself")
	}
	return p, nil
}

func sendMessage(ctx context.Context, c *call, in sendMessageIn, p pin) (Sent, error) {
	conversation := p.Conversation
	if p.Member != "" {
		err := c.messages(ctx, "messaging.ConversationWith", func(ctx context.Context, m *messaging.Client) error {
			conv, err := m.ConversationWith(ctx, p.Member)
			if conv != nil {
				conversation = conv.URN
			}
			return err
		})
		if err != nil {
			return Sent{}, err
		}
	}
	var sent *messaging.SentMessage
	err := c.messages(ctx, opSend, func(ctx context.Context, m *messaging.Client) (err error) {
		if conversation != "" {
			sent, err = m.SendText(ctx, conversation, in.Text)
		} else {
			sent, err = m.SendTextTo(ctx, p.Member, in.Text)
		}
		return err
	})
	if err != nil {
		return Sent{}, err
	}
	return Sent{ConversationID: sent.ConversationURN, MessageID: sent.URN}, nil
}

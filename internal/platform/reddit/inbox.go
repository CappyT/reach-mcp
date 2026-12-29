package reddit

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/inbox"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type inboxIn struct {
	Common
	Filter     string `json:"filter,omitempty" jsonschema:"which notifications to return; default all"`
	UnreadOnly bool   `json:"unread_only,omitempty" jsonschema:"only unread notifications; default false"`
	PageToken  string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page of the same query"`
}

// Notification is one inbox item.
type Notification struct {
	ID    string `json:"id" reddit:"Notification.ID"`
	Type  string `json:"type" reddit:"Notification.Context.MessageType"`
	Title string `json:"title" reddit:"Notification.Title"`
	// Body is the full comment when Reddit returns it, else Reddit's preview.
	Body          string `json:"body" reddit:"Comment.Content.Markdown,Notification.Body"`
	BodyTruncated bool   `json:"body_truncated"`
	Author        string `json:"author,omitempty" reddit:"Notification.Comment.AuthorInfo.DisplayName"`
	Subreddit     string `json:"subreddit,omitempty" reddit:"Post.Subreddit.Name"`
	PostID        string `json:"post_id,omitempty" reddit:"Notification.Context.Post.ID"`
	PostTitle     string `json:"post_title,omitempty" reddit:"Post.Title"`
	CommentID     string `json:"comment_id,omitempty" reddit:"Notification.Comment.ID"`
	SentAt        string `json:"sent_at" reddit:"Notification.SentAt"`
	Unread        bool   `json:"unread" reddit:"Notification.ReadAt"`
	URL           string `json:"url" reddit:"Notification.DeeplinkURL"`
}

type inboxOut struct {
	Notifications []Notification `json:"notifications"`
	UnseenCount   *int64         `json:"unseen_count,omitempty"`
	NextPageToken string         `json:"next_page_token,omitempty"`
	Untrusted     bool           `json:"untrusted"`
}

// inboxToken binds the cursor to the query that produced it.
type inboxToken struct {
	Filter     string `json:"f"`
	UnreadOnly bool   `json:"u,omitempty"`
	After      string `json:"a"`
}

func (a *Adapter) inboxTool() server.Tool {
	shape := func(tool *mcp.Tool) {
		s := schemaFor[inboxIn]()
		s.Properties["filter"].Enum = []any{"all", "replies", "mentions"}
		tool.InputSchema = s
	}
	return addTool(a, "reddit_get_inbox",
		"Read the Account's notifications, newest first: replies, mentions and others. A page can hold fewer items than expected, so read on until next_page_token is empty. unseen_count is the badge of the Reddit app and can be 0 while items are unread."+untrustedNote,
		shape, a.getInbox)
}

func (a *Adapter) getInbox(ctx context.Context, c *call, in inboxIn) (inboxOut, error) {
	query := inboxToken{Filter: cmp.Or(in.Filter, "all"), UnreadOnly: in.UnreadOnly}
	filter, err := inbox.ParseFilter(query.Filter)
	if err != nil {
		return inboxOut{}, tools.Invalid(err.Error())
	}
	filter.UnreadOnly = in.UnreadOnly
	filter.Kinds = []inbox.ElementKind{inbox.KindNotification}
	opts := inbox.Options{Include: inbox.Include{Announcement: new(false)}}
	if in.PageToken != "" {
		var tok inboxToken
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return inboxOut{}, err
		}
		opts.After = tok.After
		tok.After = ""
		if tok != query || opts.After == "" {
			return inboxOut{}, tools.Invalid("page_token belongs to another inbox query")
		}
	}

	var page *inbox.Page
	err = c.do(ctx, "GetInboxNotificationFeedV2", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = inbox.Notifications(ctx, gc, opts)
		return err
	})
	if err != nil {
		return inboxOut{}, err
	}
	out := inboxOut{Notifications: []Notification{}, Untrusted: true}
	if page.PageInfo.HasNextPage && page.PageInfo.EndCursor != "" {
		query.After = page.PageInfo.EndCursor
		out.NextPageToken = tools.EncodePageToken(query)
	}
	if in.PageToken == "" {
		var counts *model.BadgeCounts
		err := c.do(ctx, "BadgeCountV2", func(ctx context.Context, gc *gql.Client) (err error) {
			counts, err = inbox.Counts(ctx, gc, inbox.CountsOptions{})
			return err
		})
		if err != nil {
			return inboxOut{}, err
		}
		if tab := counts.NotificationInboxTab; tab != nil {
			out.UnseenCount = new(tab.Count.Int64())
		}
	}

	elements := page.Filter(filter).Elements
	var postIDs []string
	for _, e := range elements {
		if id := notificationPostID(e.Notification); id != "" {
			postIDs = append(postIDs, id)
		}
	}
	posts, err := a.hydrate(ctx, c, postIDs)
	if err != nil {
		return inboxOut{}, err
	}
	var commentIDs []string
	for _, e := range elements {
		n := e.Notification
		id := notificationPostID(n)
		if !c.nsfw && (id != "" || needsPost(n)) && hiddenPost(posts, id) {
			continue
		}
		item := newNotification(n, id, posts[id], a.limits.BodyCut)
		if item.CommentID != "" {
			commentIDs = append(commentIDs, item.CommentID)
		}
		out.Notifications = append(out.Notifications, item)
	}
	full, err := liveComments(ctx, c, commentIDs)
	if err != nil {
		return inboxOut{}, err
	}
	for i := range out.Notifications {
		item := &out.Notifications[i]
		if cm, ok := full[item.CommentID]; ok {
			item.Body, item.BodyTruncated = tools.Cut(markdown(cm.Content), a.limits.BodyCut)
		}
	}
	return out, nil
}

// needsPost reports whether a notification is always about a post, so that a
// missing post id leaves its NSFW flag unknown.
func needsPost(n *model.Notification) bool {
	return slices.Contains(inbox.ReplyKinds, n.MessageType()) || slices.Contains(inbox.MentionKinds, n.MessageType())
}

var postPath = regexp.MustCompile(`/comments/([0-9a-z]+)`)

// notificationPostID returns the id of the post a notification is about, or
// "". A comment reply names its post only in its link, and an award only in
// its link or the link of its target.
func notificationPostID(n *model.Notification) string {
	links := []string{n.DeeplinkURL}
	if nc := n.Context; nc != nil {
		if nc.Post != nil && nc.Post.ID != "" {
			return nc.Post.ID
		}
		if nc.Awarding != nil && nc.Awarding.Target != nil {
			links = append(links, nc.Awarding.Target.Permalink)
		}
	}
	for _, link := range links {
		if m := postPath.FindStringSubmatch(link); m != nil {
			return "t3_" + m[1]
		}
	}
	return ""
}

func newNotification(n *model.Notification, postID string, p Post, bodyCut int) Notification {
	body, cut := tools.Cut(n.Body, bodyCut)
	out := Notification{
		ID:            n.ID,
		Type:          strings.ToLower(string(n.MessageType())),
		Title:         n.Title,
		Body:          body,
		BodyTruncated: cut,
		Subreddit:     p.Subreddit,
		PostID:        postID,
		PostTitle:     p.Title,
		SentAt:        timeString(n.SentAt),
		Unread:        n.IsUnread(),
		URL:           n.DeeplinkURL,
	}
	if cm := n.Comment; cm != nil {
		out.CommentID = cm.ID
		if cm.AuthorInfo != nil {
			out.Author = cm.AuthorInfo.DisplayName
		}
	}
	return out
}

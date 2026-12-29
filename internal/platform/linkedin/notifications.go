package linkedin

import (
	"context"

	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/notifications"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const notificationsTool = "linkedin_get_notifications"

type notificationsIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type notificationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Notifications []Notification `json:"notifications"`
	// UnseenCount is on the first page only.
	UnseenCount   *int   `json:"unseen_count,omitempty"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

// Notification is one notification. Type is LinkedIn's value.
type Notification struct {
	Type          string `json:"type,omitempty"`
	Text          string `json:"text,omitempty"`
	TextTruncated bool   `json:"text_truncated,omitzero"`
	PublishedAt   string `json:"published_at,omitempty"`
	Read          bool   `json:"read"`
	URL           string `json:"url,omitempty"`
}

func (a *Adapter) notificationsTool() server.Tool {
	return addTool(a, notificationsTool, notificationsDescription, nil, getNotifications)
}

func getNotifications(ctx context.Context, c *call, in notificationsIn) (notificationsOut, error) {
	tok, err := readPageToken(in.PageToken, notificationsTool)
	if err != nil {
		return notificationsOut{}, err
	}
	var page *notifications.Page
	err = c.do(ctx, "notifications.List", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = notifications.New(gc).List(ctx, tok.options())
		return err
	})
	if err != nil {
		return notificationsOut{}, err
	}
	out := notificationsOut{Untrusted: true, Notifications: []Notification{}, NextPageToken: tok.next(page.Next)}
	if in.PageToken == "" {
		out.UnseenCount = &page.Unseen
	}
	for _, n := range page.Notifications {
		item := Notification{Type: n.Type, PublishedAt: tools.TimeString(n.PublishedAt), Read: n.Read, URL: n.URL}
		item.Text, item.TextTruncated = tools.Cut(n.Text, c.a.limits.BodyCut)
		out.Notifications = append(out.Notifications, item)
	}
	return out, nil
}

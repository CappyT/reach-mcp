package instagram

import (
	"cmp"
	"context"
	"encoding/json"
	"regexp"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/model"
	"github.com/CappyT/go-instagram/notifications"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const notificationsTool = "instagram_get_notifications"

type notificationsIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type notificationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Notifications []Notification `json:"notifications"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

// Notification is one row of the activity feed. Type is Instagram's value.
type Notification struct {
	Type             string   `json:"type,omitempty"`
	Text             string   `json:"text,omitempty"`
	TextTruncated    bool     `json:"text_truncated,omitzero"`
	PublishedAt      string   `json:"published_at,omitempty"`
	Actor            string   `json:"actor,omitempty"`
	Comment          string   `json:"comment,omitempty"`
	CommentTruncated bool     `json:"comment_truncated,omitzero"`
	PostIDs          []string `json:"post_ids,omitempty"`
	New              bool     `json:"new,omitzero"`
}

func (a *Adapter) notificationsTool() server.Tool {
	return addTool(a, notificationsTool, notificationsDescription, nil, getNotifications)
}

func getNotifications(ctx context.Context, c *call, in notificationsIn) (notificationsOut, error) {
	tok, err := readPageToken(in.PageToken, notificationsTool)
	if err != nil {
		return notificationsOut{}, err
	}
	var page *notifications.Inbox
	err = c.do(ctx, "notifications.Inbox", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Notifications().Inbox(ctx, notifications.Options{
			MaxID: tok.MaxID, FirstRecordTimestamp: json.Number(tok.FirstRecord), PageNum: tok.Page,
		})
		return err
	})
	if err != nil {
		return notificationsOut{}, err
	}
	out := notificationsOut{Untrusted: true, Notifications: []Notification{}}
	if !page.IsLastPage {
		tok.FirstRecord = page.FirstRecordTimestamp.String()
		tok.Page++
		out.NextPageToken = tok.next("", page.NextMaxID)
	}
	add := func(rows []model.Notification, isNew bool) {
		for _, n := range rows {
			out.Notifications = append(out.Notifications, newNotification(n, isNew, c.a.limits.BodyCut))
		}
	}
	add(page.PriorityStories, true)
	add(page.NewStories, true)
	add(page.OldStories, false)
	return out, nil
}

// richName matches a marked name of rich_text: {name|color|style|link|...}.
var richName = regexp.MustCompile(`\{([^|{}]*)\|[^{}]*\}`)

func newNotification(n model.Notification, isNew bool, bodyCut int) Notification {
	out := Notification{Type: n.NotifName, New: isNew}
	if n.Args == nil {
		return out
	}
	text := cmp.Or(n.Args.Text, richName.ReplaceAllString(n.Args.RichText, "$1"), n.Args.SubText)
	out.Text, out.TextTruncated = tools.Cut(text, bodyCut)
	out.Comment, out.CommentTruncated = tools.Cut(n.Args.CommentText, bodyCut)
	out.PublishedAt = unixTime(n.Args.Timestamp)
	out.Actor = n.Args.ProfileName
	for _, m := range n.Args.Media {
		out.PostIDs = append(out.PostIDs, m.ID.String())
	}
	return out
}

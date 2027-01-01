package twitter

import (
	"cmp"
	"context"
	"encoding/binary"
	"maps"
	"slices"
	"strconv"
	"strings"

	gotwitter "github.com/CappyT/go-twitter"
	"github.com/CappyT/go-twitter/model"
	"github.com/CappyT/go-twitter/notifications"
	"github.com/CappyT/go-twitter/timelines"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	feedTool          = "x_get_feed"
	searchTool        = "x_search"
	notificationsTool = "x_get_notifications"

	sourceForYou    = "for_you"
	sourceFollowing = "following"
	sourceBookmarks = "bookmarks"

	typeTop    = "top"
	typeLatest = "latest"
	typePeople = "people"

	filterMentions = "mentions"

	// followingPage bounds a page of Following: X sent 95 posts for a count of 20.
	followingPage = 20
)

type feedIn struct {
	Common
	Source    string `json:"source,omitempty" jsonschema:"which timeline to read; default for_you"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

func (a *Adapter) feedTool() server.Tool {
	return addTool(a, feedTool, feedDescription,
		map[string][]any{"source": {sourceForYou, sourceFollowing, sourceBookmarks}},
		func(ctx context.Context, c *call, in feedIn) (postsOut, error) {
			source := cmp.Or(in.Source, sourceForYou)
			tok, err := readPageToken(in.PageToken, feedTool, source)
			if err != nil {
				return postsOut{}, err
			}
			page, err := get(ctx, c, "timelines."+source, func(ctx context.Context, sess *gotwitter.Session) (*model.PostPage, error) {
				opts := model.PageOptions{Cursor: tok.Cursor}
				switch source {
				case sourceFollowing:
					return sess.Timelines().Following(ctx, opts)
				case sourceBookmarks:
					return sess.Timelines().Bookmarks(ctx, opts)
				}
				return sess.Timelines().ForYou(ctx, opts)
			})
			if err != nil {
				return postsOut{}, err
			}
			found, next := page.Posts, tok.next(page.Next)
			if source == sourceFollowing {
				found, next = tok.split(page)
			}
			return postsOut{Untrusted: true, Posts: newPosts(found, a.limits.BodyCut), NextPageToken: next}, nil
		})
}

// split returns the next followingPage posts of page, which X sent for p.Cursor,
// and the token of the rest. That token reads the same cursor again and names the
// returned posts, so a post that moves or comes in between two reads is neither
// skipped nor repeated.
func (p pageToken) split(page *model.PostPage) ([]model.Post, string) {
	seen := unpackIDs(p.Seen)
	returned := slices.Collect(maps.Keys(seen))
	var rest, unnamed []model.Post
	for _, post := range page.Posts {
		id, err := strconv.ParseUint(post.ID, 10, 64)
		switch {
		case err != nil:
			unnamed = append(unnamed, post)
		case !seen[id]:
			seen[id] = true
			rest = append(rest, post)
			returned = append(returned, id)
		}
	}
	if len(rest) <= followingPage {
		return append(rest, unnamed...), p.next(page.Next)
	}
	p.Seen = packIDs(returned[:len(returned)-len(rest)+followingPage])
	return rest[:followingPage], tools.EncodePageToken(p)
}

// packIDs stores ids as the distances between them, which are much shorter.
func packIDs(ids []uint64) []byte {
	slices.Sort(ids)
	var out []byte
	var last uint64
	for _, id := range ids {
		out = binary.AppendUvarint(out, id-last)
		last = id
	}
	return out
}

func unpackIDs(b []byte) map[uint64]bool {
	ids := make(map[uint64]bool)
	var last uint64
	for len(b) > 0 {
		distance, n := binary.Uvarint(b)
		if n <= 0 {
			break
		}
		last, b = last+distance, b[n:]
		ids[last] = true
	}
	return ids
}

type searchIn struct {
	Common
	Query     string `json:"query" jsonschema:"what to search for"`
	Type      string `json:"type,omitempty" jsonschema:"top (default) or latest posts, or people"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// searchOut has Posts for a post search and People for a search of people.
type searchOut struct {
	Untrusted     bool      `json:"untrusted"`
	Posts         []Post    `json:"posts,omitzero"`
	People        []Profile `json:"people,omitzero"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) searchTool() server.Tool {
	return addTool(a, searchTool, searchDescription,
		map[string][]any{"type": {typeTop, typeLatest, typePeople}},
		func(ctx context.Context, c *call, in searchIn) (searchOut, error) {
			if strings.TrimSpace(in.Query) == "" {
				return searchOut{}, tools.Invalid("query is empty")
			}
			kind := cmp.Or(in.Type, typeTop)
			tok, err := readPageToken(in.PageToken, searchTool, in.Query, kind)
			if err != nil {
				return searchOut{}, err
			}
			opts := model.PageOptions{Cursor: tok.Cursor}
			if kind == typePeople {
				page, err := get(ctx, c, "timelines.SearchPeople", func(ctx context.Context, sess *gotwitter.Session) (*model.UserPage, error) {
					return sess.Timelines().SearchPeople(ctx, in.Query, opts)
				})
				if err != nil {
					return searchOut{}, err
				}
				out := searchOut{Untrusted: true, People: []Profile{}, NextPageToken: tok.next(page.Next)}
				for _, u := range page.Users {
					out.People = append(out.People, newProfile(u, a.limits.BodyCut))
				}
				return out, nil
			}
			order := timelines.Top
			if kind == typeLatest {
				order = timelines.Latest
			}
			page, err := get(ctx, c, "timelines.SearchPosts", func(ctx context.Context, sess *gotwitter.Session) (*model.PostPage, error) {
				return sess.Timelines().SearchPosts(ctx, in.Query, order, opts)
			})
			if err != nil {
				return searchOut{}, err
			}
			return searchOut{Untrusted: true, Posts: newPosts(page.Posts, a.limits.BodyCut), NextPageToken: tok.next(page.Next)}, nil
		})
}

type notificationsIn struct {
	Common
	Filter    string `json:"filter,omitempty" jsonschema:"all (default) or only mentions"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type notificationsOut struct {
	Untrusted     bool           `json:"untrusted"`
	Notifications []Notification `json:"notifications"`
	NextPageToken string         `json:"next_page_token,omitempty"`
}

// Notification is one notification. A mention, a reply or a quote has Post. The
// others have a text, and the users and posts that it is about.
type Notification struct {
	ID string `json:"id"`
	// Kind is the name that X gives the entry, such as users_liked_your_tweet.
	Kind      string       `json:"kind,omitempty"`
	Text      string       `json:"text,omitempty"`
	URL       string       `json:"url,omitempty"`
	CreatedAt string       `json:"created_at,omitempty"`
	Unread    bool         `json:"unread"`
	Post      *Post        `json:"post,omitempty"`
	Users     []Author     `json:"users,omitempty"`
	Posts     []PostFields `json:"posts,omitempty"`
	// Unreadable tells that go-twitter does not know the form of this entry.
	Unreadable bool `json:"unreadable,omitzero"`
}

func (a *Adapter) notificationsTool() server.Tool {
	return addTool(a, notificationsTool, notificationsDescription,
		map[string][]any{"filter": {filterAll, filterMentions}},
		func(ctx context.Context, c *call, in notificationsIn) (notificationsOut, error) {
			filter := cmp.Or(in.Filter, filterAll)
			tok, err := readPageToken(in.PageToken, notificationsTool, filter)
			if err != nil {
				return notificationsOut{}, err
			}
			which := notifications.All
			if filter == filterMentions {
				which = notifications.Mentions
			}
			page, err := get(ctx, c, "notifications.List", func(ctx context.Context, sess *gotwitter.Session) (*notifications.Page, error) {
				return sess.Notifications().List(ctx, which, model.PageOptions{Cursor: tok.Cursor})
			})
			if err != nil {
				return notificationsOut{}, err
			}
			out := notificationsOut{Untrusted: true, Notifications: []Notification{}, NextPageToken: tok.next(page.Next)}
			for _, n := range page.Notifications {
				out.Notifications = append(out.Notifications, newNotification(n, a.limits.BodyCut))
			}
			return out, nil
		})
}

func newNotification(n notifications.Notification, bodyCut int) Notification {
	out := Notification{ID: n.ID, Kind: n.Kind, URL: n.URL, CreatedAt: tools.TimeString(n.At), Unread: n.Unread, Unreadable: n.Unreadable}
	out.Text, _ = tools.Cut(n.Text, bodyCut)
	if n.Post != nil {
		out.Post = new(newPost(*n.Post, bodyCut))
	}
	if len(n.Users) > 0 {
		out.Users = newAuthors(n.Users)
	}
	for _, p := range n.Posts {
		out.Posts = append(out.Posts, newPostFields(p, bodyCut))
	}
	return out
}

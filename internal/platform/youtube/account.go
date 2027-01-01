package youtube

import (
	"cmp"
	"context"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/server"
)

const (
	feedTool          = "youtube_get_feed"
	subscriptionsTool = "youtube_list_subscriptions"
	playlistsTool     = "youtube_list_playlists"
	notificationsTool = "youtube_get_notifications"

	feedSubscriptions = "subscriptions"
	feedHome          = "home"
	feedHistory       = "history"
)

type feedIn struct {
	Common
	Feed      string `json:"feed,omitempty" jsonschema:"which feed; default subscriptions"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

func (a *Adapter) feedTool() server.Tool {
	return addTool(a, feedTool, feedDescription, map[string][]any{"feed": {feedSubscriptions, feedHome, feedHistory}}, getFeed)
}

func getFeed(ctx context.Context, c *call, in feedIn) (videosOut, error) {
	feed := cmp.Or(in.Feed, feedSubscriptions)
	tok, err := readPageToken(in.PageToken, feedTool, c.account, feed)
	if err != nil {
		return videosOut{}, err
	}
	op, read := "SubscriptionFeed", (*goyoutube.Session).SubscriptionFeed
	switch feed {
	case feedHome:
		op, read = "Home", (*goyoutube.Session).Home
	case feedHistory:
		op, read = "History", (*goyoutube.Session).History
	}
	page, err := own(ctx, c, op, func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Video], error) {
		return read(sess, ctx, tok.Next)
	})
	if err != nil {
		return videosOut{}, err
	}
	return videosOut{Untrusted: true, Videos: newVideos(page.Items), NextPageToken: tok.next(page.Next)}, nil
}

type pageIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

type subscriptionsOut struct {
	Untrusted     bool      `json:"untrusted"`
	Channels      []Channel `json:"channels"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

func (a *Adapter) subscriptionsTool() server.Tool {
	return addTool(a, subscriptionsTool, subscriptionsDescription, nil, listSubscriptions)
}

func listSubscriptions(ctx context.Context, c *call, in pageIn) (subscriptionsOut, error) {
	tok, err := readPageToken(in.PageToken, subscriptionsTool, c.account)
	if err != nil {
		return subscriptionsOut{}, err
	}
	page, err := own(ctx, c, "Subscriptions", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Channel], error) {
		return sess.Subscriptions(ctx, tok.Next)
	})
	if err != nil {
		return subscriptionsOut{}, err
	}
	return subscriptionsOut{Untrusted: true, Channels: newChannels(page.Items), NextPageToken: tok.next(page.Next)}, nil
}

type playlistsIn struct {
	Common
	Playlist  string `json:"playlist,omitempty" jsonschema:"URL or id of a playlist of the Account, whose videos to read; WL is Watch later and LL is Liked videos"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// playlistsOut holds the playlists, or the videos of the one that the call
// names.
type playlistsOut struct {
	Untrusted     bool       `json:"untrusted"`
	Playlists     []Playlist `json:"playlists,omitzero"`
	Videos        []Video    `json:"videos,omitzero"`
	NextPageToken string     `json:"next_page_token,omitempty"`
}

func (a *Adapter) playlistsTool() server.Tool {
	return addTool(a, playlistsTool, playlistsDescription, nil, listPlaylists)
}

func listPlaylists(ctx context.Context, c *call, in playlistsIn) (playlistsOut, error) {
	var id string
	if in.Playlist != "" {
		var err error
		if id, err = goyoutube.PlaylistID(in.Playlist); err != nil {
			return playlistsOut{}, err
		}
	}
	tok, err := readPageToken(in.PageToken, playlistsTool, c.account, id)
	if err != nil {
		return playlistsOut{}, err
	}
	if id != "" {
		page, err := own(ctx, c, "Playlist", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.PlaylistPage, error) {
			return sess.Playlist(ctx, id, tok.Next)
		})
		if err != nil {
			return playlistsOut{}, err
		}
		return playlistsOut{Untrusted: true, Videos: newVideos(page.Items), NextPageToken: tok.next(page.Next)}, nil
	}
	page, err := own(ctx, c, "MyPlaylists", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Playlist], error) {
		return sess.MyPlaylists(ctx, tok.Next)
	})
	if err != nil {
		return playlistsOut{}, err
	}
	return playlistsOut{Untrusted: true, Playlists: newPlaylists(page.Items), NextPageToken: tok.next(page.Next)}, nil
}

type notificationsOut struct {
	Untrusted     bool                     `json:"untrusted"`
	Notifications []goyoutube.Notification `json:"notifications"`
	NextPageToken string                   `json:"next_page_token,omitempty"`
}

func (a *Adapter) notificationsTool() server.Tool {
	return addTool(a, notificationsTool, notificationsDescription, nil, getNotifications)
}

func getNotifications(ctx context.Context, c *call, in pageIn) (notificationsOut, error) {
	tok, err := readPageToken(in.PageToken, notificationsTool, c.account)
	if err != nil {
		return notificationsOut{}, err
	}
	page, err := own(ctx, c, "Notifications", func(ctx context.Context, sess *goyoutube.Session) (*goyoutube.Page[goyoutube.Notification], error) {
		return sess.Notifications(ctx, tok.Next)
	})
	if err != nil {
		return notificationsOut{}, err
	}
	return notificationsOut{Untrusted: true, Notifications: page.Items, NextPageToken: tok.next(page.Next)}, nil
}

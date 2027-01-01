package telegram

import (
	"context"
	"fmt"
	"slices"

	gotelegram "github.com/CappyT/go-telegram"

	"github.com/CappyT/reach-mcp/internal/server"
)

type channelStatsIn struct {
	Common
	Channel string   `json:"channel" jsonschema:"@username or t.me link of a public channel that the Account administers"`
	Graphs  []string `json:"graphs,omitempty" jsonschema:"values over time to add"`
}

// channelStatsOut is the analytics of a channel over the period that Telegram
// chooses, next to the values of the period before.
type channelStatsOut struct {
	URL              string `json:"url"`
	From             string `json:"from"`
	To               string `json:"to"`
	Followers        Change `json:"followers"`
	ViewsPerPost     Change `json:"views_per_post"`
	SharesPerPost    Change `json:"shares_per_post"`
	ReactionsPerPost Change `json:"reactions_per_post"`
	// NotificationsOnPercent is the part of the followers with notifications.
	NotificationsOnPercent float64      `json:"notifications_on_percent"`
	Posts                  []PostTotals `json:"posts"`
	GraphSet
}

// Change is a metric of the period and of the period before.
type Change struct {
	Value    float64 `json:"value"`
	Previous float64 `json:"previous"`
}

// PostTotals are the counters of one post.
type PostTotals struct {
	ID        int    `json:"id"`
	URL       string `json:"url"`
	Views     int    `json:"views"`
	Forwards  int    `json:"forwards"`
	Reactions int    `json:"reactions"`
}

// GraphSet is the values over time that the caller asked for.
type GraphSet struct {
	Graphs []Graph `json:"graphs,omitempty"`
	// MissingGraphs gives the reason of Telegram for each graph without data.
	MissingGraphs map[string]string `json:"missing_graphs,omitempty"`
}

// Graph is one chart.
type Graph struct {
	Name string `json:"name"`
	// X holds days, or the hours 0 to 23 for top_hours.
	X      []string `json:"x"`
	Series []Series `json:"series"`
}

// Series is one line of a Graph, with one value for each X.
type Series struct {
	Name   string    `json:"name"`
	Values []float64 `json:"values"`
}

func newGraphs(graphs []gotelegram.Graph, missing map[string]string) GraphSet {
	out := GraphSet{MissingGraphs: missing}
	for _, g := range graphs {
		series := []Series{}
		for _, s := range g.Series {
			series = append(series, Series(s))
		}
		out.Graphs = append(out.Graphs, Graph{Name: g.Name, X: g.X, Series: series})
	}
	return out
}

func postTotals(channel gotelegram.Peer, p gotelegram.PostCounters) PostTotals {
	return PostTotals{
		ID: p.MessageID, URL: fmt.Sprintf("%s%s/%d", siteURL, channel.Username, p.MessageID),
		Views: p.Views, Forwards: p.Forwards, Reactions: p.Reactions,
	}
}

func (a *Adapter) channelStatsTool() server.Tool {
	var names []any
	for _, name := range gotelegram.GraphNames() {
		names = append(names, name)
	}
	return addTool(a, toolsetRead, "telegram_get_channel_stats", channelStatsDescription, map[string][]any{"graphs": names}, getChannelStats)
}

func getChannelStats(ctx context.Context, c *call, in channelStatsIn) (channelStatsOut, error) {
	t, err := c.publicChannel(ctx, in.Channel)
	if err != nil {
		return channelStatsOut{}, err
	}
	slices.Sort(in.Graphs)
	stats, err := get(ctx, c, "ChannelStats", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.ChannelStats, error) {
		return sess.ChannelStats(ctx, t.Peer.ID, gotelegram.StatsOptions{Graphs: slices.Compact(in.Graphs)})
	})
	if err != nil {
		return channelStatsOut{}, err
	}
	change := func(c gotelegram.Change) Change { return Change{Value: c.Current, Previous: c.Previous} }
	out := channelStatsOut{
		URL: siteURL + t.Peer.Username, From: day(stats.Since), To: day(stats.Until),
		Followers: change(stats.Followers), ViewsPerPost: change(stats.ViewsPerPost),
		SharesPerPost: change(stats.SharesPerPost), ReactionsPerPost: change(stats.ReactionsPerPost),
		NotificationsOnPercent: stats.NotificationsOn, Posts: []PostTotals{}, GraphSet: newGraphs(stats.Graphs, stats.Missing),
	}
	for _, p := range stats.Posts {
		out.Posts = append(out.Posts, postTotals(t.Peer, p))
	}
	return out, nil
}

type postStatsIn struct {
	Common
	Post    string `json:"post" jsonschema:"t.me link of a post in a public channel"`
	History bool   `json:"history,omitempty" jsonschema:"also views and reactions over time"`
}

type postStatsOut struct {
	PostTotals
	Comments        int        `json:"comments"`
	ReactionsByType []Reaction `json:"reactions_by_type,omitempty"`
	GraphSet
}

func (a *Adapter) postStatsTool() server.Tool {
	return addTool(a, toolsetRead, "telegram_get_post_stats", postStatsDescription, nil, func(ctx context.Context, c *call, in postStatsIn) (postStatsOut, error) {
		t, err := c.publicChannel(ctx, in.Post)
		if err != nil {
			return postStatsOut{}, err
		}
		if t.MessageID == 0 {
			return postStatsOut{}, errNoPost
		}
		stats, err := get(ctx, c, "PostStats", func(ctx context.Context, sess *gotelegram.Session) (*gotelegram.PostStats, error) {
			return sess.PostStats(ctx, t.Peer.ID, t.MessageID, in.History)
		})
		if err != nil {
			return postStatsOut{}, err
		}
		return postStatsOut{
			PostTotals: postTotals(t.Peer, stats.PostCounters), Comments: stats.Comments,
			ReactionsByType: newReactions(stats.ByReaction), GraphSet: newGraphs(stats.Graphs, stats.Missing),
		}, nil
	})
}

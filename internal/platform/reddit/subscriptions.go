package reddit

import (
	"context"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/subreddits"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// subscriptionsPageSize is sent on every call, because go-reddit sends no size
// by default. Reddit accepts it.
const subscriptionsPageSize = 100

type subscriptionsIn struct {
	Common
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page"`
}

type subscriptionsOut struct {
	Subreddits    []Community `json:"subreddits"`
	NextPageToken string      `json:"next_page_token,omitempty"`
}

type subscriptionsToken struct {
	After string `json:"a"`
}

func (a *Adapter) subscriptionsTool() server.Tool {
	return addTool(a, "reddit_list_subscriptions",
		"List the subreddits that the Account is subscribed to.",
		nil, listSubscriptions)
}

func listSubscriptions(ctx context.Context, c *call, in subscriptionsIn) (subscriptionsOut, error) {
	var tok subscriptionsToken
	if in.PageToken != "" {
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return subscriptionsOut{}, err
		}
	}
	var page *subreddits.Page
	err := c.do(ctx, "SubscribedSubreddits", func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = subreddits.Subscribed(ctx, gc, subreddits.ListOptions{After: tok.After, Limit: subscriptionsPageSize})
		return err
	})
	if err != nil {
		return subscriptionsOut{}, err
	}
	out := subscriptionsOut{Subreddits: []Community{}}
	for _, s := range page.Subreddits {
		if s.IsNsfw && !c.nsfw {
			continue
		}
		out.Subreddits = append(out.Subreddits, newCommunity(s))
	}
	if page.PageInfo.HasNextPage && page.PageInfo.EndCursor != "" {
		out.NextPageToken = tools.EncodePageToken(subscriptionsToken{After: page.PageInfo.EndCursor})
	}
	return out, nil
}

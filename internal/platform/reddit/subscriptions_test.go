package reddit

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	subscriptionsTool = "reddit_list_subscriptions"
	subscriptionsOp   = "SubscribedSubreddits"
)

func subscriptionsPage(pageInfo string, nodes ...string) reddittest.Response {
	return reddittest.Response{Body: `{"data":{"identity":{
		"subscribedSubreddits":{"edges":[{"node":` + strings.Join(nodes, `},{"node":`) + `}],"pageInfo":` + pageInfo + `},
		"followedRedditorsInfo":{"edges":[],"pageInfo":{"hasNextPage":false,"endCursor":null}}}}}`}
}

func subscriptionNames(out subscriptionsOut) string {
	names := []string{}
	for _, s := range out.Subreddits {
		names = append(names, s.Name)
	}
	return strings.Join(names, ",")
}

func TestSubscriptions(t *testing.T) {
	h := newAdapterHarness(t, 10, (*Adapter).subscriptionsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(subscriptionsOp, subscriptionsPage(`{"hasNextPage":true,"endCursor":"cursor-1"}`,
		`{"__typename":"Subreddit","id":"t5_1","name":"golang","title":"Go","publicDescriptionText":"About Go.","subscribersCount":300,"createdAt":"2009-11-10T20:22:38.000000+0000","isNsfw":false}`,
		`{"__typename":"Subreddit","id":"t5_2","name":"adultplace","title":"Adult place","isNsfw":true}`))

	var first subscriptionsOut
	h.result(t, subscriptionsTool, nil, &first)
	want := Community{Name: "golang", Title: "Go", Description: "About Go.", Subscribers: 300, CreatedAt: "2009-11-10T20:22:38Z"}
	if len(first.Subreddits) != 1 || first.Subreddits[0] != want {
		t.Errorf("subreddits = %+v, want %+v only", first.Subreddits, want)
	}
	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(subscriptionsOp), &vars); err != nil || vars["first"] != 100.0 {
		t.Errorf("variables = %v (%v), want first 100", vars, err)
	}

	var all subscriptionsOut
	h.result(t, subscriptionsTool, map[string]any{"include_nsfw": true}, &all)
	if got := subscriptionNames(all); got != "golang,adultplace" {
		t.Errorf("include_nsfw = %s, want golang,adultplace", got)
	}

	h.fake.SetOperation(subscriptionsOp, subscriptionsPage(`{"hasNextPage":false,"endCursor":"cursor-2"}`,
		`{"__typename":"Subreddit","id":"t5_3","name":"rust","title":"Rust","isNsfw":false}`))
	var second subscriptionsOut
	h.result(t, subscriptionsTool, map[string]any{"page_token": first.NextPageToken}, &second)
	if got := subscriptionNames(second); got != "rust" || second.NextPageToken != "" {
		t.Errorf("second page = %s with token %q, want rust and no token", got, second.NextPageToken)
	}
	vars = nil
	if err := json.Unmarshal(h.fake.LastVariables(subscriptionsOp), &vars); err != nil || vars["after"] != "cursor-1" {
		t.Errorf("variables = %v (%v), want the cursor of the first page", vars, err)
	}

	h.toolError(t, subscriptionsTool, map[string]any{"page_token": "garbage"}, tools.CodeInvalidArgument)
}

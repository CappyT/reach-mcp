package reddit

import (
	"context"
	"errors"
	"fmt"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/subreddits"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type subredditIn struct {
	Common
	Name string `json:"name" jsonschema:"subreddit name, with or without the r/ prefix"`
}

// Rule is one community rule.
type Rule struct {
	Title string `json:"title" reddit:"SubredditRule.Name"`
	// The rule document selects only the HTML body, so this is HTML, not markdown.
	Description string `json:"description" reddit:"SubredditRule.Content.HTML"`
}

// SubredditResult is the community plus its rules.
type SubredditResult struct {
	Community
	Rules []Rule `json:"rules"`
}

func (a *Adapter) subredditTool() server.Tool {
	return addTool(a, "reddit_get_subreddit",
		"Get a subreddit's title, description, subscriber count, creation time and rules.",
		nil, getSubreddit)
}

func getSubreddit(ctx context.Context, c *call, in subredditIn) (SubredditResult, error) {
	sub, err := c.subreddit(ctx, in.Name)
	if err != nil {
		return SubredditResult{}, err
	}

	var rules []model.SubredditRule
	err = c.do(ctx, "GetSubredditRules", func(ctx context.Context, gc *gql.Client) (err error) {
		rules, _, err = subreddits.AllRules(ctx, gc, in.Name)
		return err
	})
	if err != nil {
		return SubredditResult{}, err
	}
	out := SubredditResult{Community: newCommunity(*sub), Rules: make([]Rule, 0, len(rules))}
	for _, r := range rules {
		out.Rules = append(out.Rules, Rule{Title: r.Name, Description: htmlBody(r.Content)})
	}
	return out, nil
}

// subreddit reads the community name. It fails for an unavailable one with the
// reason, and for an NSFW one without include_nsfw with not_found.
func (c *call) subreddit(ctx context.Context, name string) (*model.Subreddit, error) {
	var sub *model.Subreddit
	err := c.do(ctx, "SubredditInfoByName", func(ctx context.Context, gc *gql.Client) (err error) {
		sub, err = subreddits.Get(ctx, gc, name)
		return err
	})
	if un, ok := errors.AsType[*model.UnavailableError](err); ok {
		return nil, c.unavailableSubreddit(ctx, name, un)
	}
	if err != nil {
		return nil, err
	}
	if sub.IsNsfw && !c.nsfw {
		return nil, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("subreddit %q not found", name)}
	}
	return sub, nil
}

// unavailableSubreddit asks Reddit why the community is unavailable. When that
// second call fails or answers nothing, the reason is the __typename.
func (c *call) unavailableSubreddit(ctx context.Context, name string, un *model.UnavailableError) error {
	reason := ""
	err := c.do(ctx, "GetUnavailableSubredditReason", func(ctx context.Context, gc *gql.Client) (err error) {
		reason, err = subreddits.UnavailableReason(ctx, gc, name)
		return err
	})
	if err != nil {
		if _, ok := errors.AsType[*model.NotFoundError](err); !ok {
			return err
		}
		reason = ""
	}
	if reason == "" {
		reason = un.Typename
	}
	return &tools.Error{Code: tools.CodeUnavailable, Msg: fmt.Sprintf("subreddit %q is unavailable: %s", name, reason), Err: un}
}

func htmlBody(c *model.Content) string {
	if c == nil {
		return ""
	}
	return c.HTML
}

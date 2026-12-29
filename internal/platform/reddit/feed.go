package reddit

import (
	"context"
	"slices"
	"strings"

	"github.com/CappyT/go-reddit/feeds"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type feedIn struct {
	Common
	Source    string `json:"source" jsonschema:"where the posts come from; saved, upvoted and home are the Account's own"`
	Name      string `json:"name,omitempty" jsonschema:"subreddit name or username; required for source subreddit and user"`
	Sort      string `json:"sort,omitempty" jsonschema:"not for saved and upvoted"`
	TimeRange string `json:"time_range,omitempty" jsonschema:"only with sort top or controversial"`
	PageToken string `json:"page_token,omitempty" jsonschema:"page_token of the previous result of the same query"`
}

type feedOut struct {
	Posts         []Post `json:"posts"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

// feedToken binds the cursor to the query that produced it.
type feedToken struct {
	Source    string `json:"s"`
	Name      string `json:"n,omitempty"`
	Sort      string `json:"o,omitempty"`
	TimeRange string `json:"t,omitempty"`
	After     string `json:"a"`
}

func (a *Adapter) feedTool() server.Tool {
	shape := func(tool *mcp.Tool) {
		s := schemaFor[feedIn]()
		s.Properties["source"].Enum = []any{"subreddit", "popular", "all", "home", "user", "saved", "upvoted"}
		s.Properties["sort"].Enum = []any{"best", "hot", "new", "top", "rising", "controversial"}
		s.Properties["time_range"].Enum = []any{"hour", "day", "week", "month", "year", "all"}
		tool.InputSchema = s
	}
	return addTool(a, "reddit_get_feed",
		"Read one page of posts from a subreddit, r/popular, r/all, the Account's home feed, a user's posts, or the Account's saved or upvoted posts.",
		shape, a.getFeed)
}

func (a *Adapter) getFeed(ctx context.Context, c *call, in feedIn) (feedOut, error) {
	opts, err := in.options()
	if err != nil {
		return feedOut{}, err
	}
	query := feedToken{Source: in.Source, Name: in.Name, Sort: in.Sort, TimeRange: in.TimeRange}
	if in.PageToken != "" {
		var tok feedToken
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return feedOut{}, err
		}
		after := tok.After
		tok.After = ""
		if tok != query {
			return feedOut{}, tools.Invalid("page_token belongs to another feed query")
		}
		opts.After = after
	}

	out := feedOut{Posts: []Post{}}
	var after string
	if in.Source == "upvoted" {
		var list *feeds.PostList
		err := c.do(ctx, "UpvotedPosts", func(ctx context.Context, gc *gql.Client) (err error) {
			list, err = feeds.Upvoted(ctx, gc, opts)
			return err
		})
		if err != nil {
			return feedOut{}, err
		}
		for _, p := range list.Items {
			if p.IsNsfw && !c.nsfw {
				continue
			}
			out.Posts = append(out.Posts, newPost(p, a.limits.BodyCut))
		}
		if list.HasNextPage {
			after = list.After
		}
	} else {
		var page *feeds.Page
		op, fetch := feedOperation(in)
		err := c.do(ctx, op, func(ctx context.Context, gc *gql.Client) (err error) {
			page, err = fetch(ctx, gc, opts)
			return err
		})
		if err != nil {
			return feedOut{}, err
		}
		ids := make([]string, len(page.Items))
		for i, s := range page.Items {
			ids[i] = s.ID
		}
		full, err := a.hydrate(ctx, c, ids)
		if err != nil {
			return feedOut{}, err
		}
		for _, s := range page.Items {
			p, ok := full[s.ID]
			if !ok {
				p = fromSummary(s, a.limits.BodyCut)
			}
			if p.NSFW && !c.nsfw {
				continue
			}
			out.Posts = append(out.Posts, p)
		}
		if page.HasNextPage {
			after = page.After
		}
	}
	if after != "" {
		query.After = after
		out.NextPageToken = tools.EncodePageToken(query)
	}
	return out, nil
}

// options validates the argument combination and maps it to go-reddit's
// uppercase enums. The schema already limits each enum to its lowercase values.
func (in feedIn) options() (feeds.Options, error) {
	var opts feeds.Options
	switch in.Source {
	case "subreddit", "user":
		if in.Name == "" {
			return opts, tools.Invalid("name is required for source " + in.Source)
		}
	case "saved", "upvoted":
		if in.Sort != "" {
			return opts, tools.Invalid("sort does not apply to source " + in.Source)
		}
	}
	if in.TimeRange != "" && in.Sort != "top" && in.Sort != "controversial" {
		return opts, tools.Invalid("time_range applies only with sort top or controversial")
	}
	if in.Sort != "" {
		sort, err := model.ParsePostSort(in.Sort)
		if err != nil {
			return opts, tools.Invalid(err.Error())
		}
		opts.Sort = sort
	}
	if in.TimeRange != "" {
		tr, err := model.ParseTimeRange(in.TimeRange)
		if err != nil {
			return opts, tools.Invalid(err.Error())
		}
		opts.Time = tr
	}
	return opts, nil
}

type feedFunc func(context.Context, *gql.Client, feeds.Options) (*feeds.Page, error)

// feedOperation returns the GraphQL operation name and the go-reddit call of
// an SDUI source. The schema enum keeps other sources out.
func feedOperation(in feedIn) (string, feedFunc) {
	switch in.Source {
	case "subreddit":
		return "SubredditFeedSdui", func(ctx context.Context, gc *gql.Client, o feeds.Options) (*feeds.Page, error) {
			return feeds.Subreddit(ctx, gc, in.Name, o)
		}
	case "popular":
		return "PopularFeedSdui", feeds.Popular
	case "all":
		return "AllFeedSdui", feeds.All
	case "home":
		return "HomeFeedSdui", feeds.Home
	case "user":
		return "SubmittedPostsFeedSdui", func(ctx context.Context, gc *gql.Client, o feeds.Options) (*feeds.Page, error) {
			return feeds.User(ctx, gc, in.Name, o)
		}
	default:
		return "SavedPostsFeedSdui", feeds.Saved
	}
}

// hydrate fetches the full posts of ids, keyed by id. Ids the server does not
// return, and deleted or unavailable posts, are absent.
func (a *Adapter) hydrate(ctx context.Context, c *call, ids []string) (map[string]Post, error) {
	full := make(map[string]Post, len(ids))
	if len(ids) == 0 {
		return full, nil
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var got []model.Post
	err := c.do(ctx, "PostsByIds", func(ctx context.Context, gc *gql.Client) (err error) {
		got, err = posts.ByIDs(ctx, gc, ids...)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, p := range got {
		if p.IsAvailable() {
			full[p.ID] = newPost(p, a.limits.BodyCut)
		}
	}
	return full, nil
}

// hiddenPost reports whether a call without include_nsfw leaves out the
// content under post id: the post is NSFW, or hydrate did not return it.
func hiddenPost(full map[string]Post, id string) bool {
	p, ok := full[id]
	return !ok || p.NSFW
}

// fromSummary builds the item of a post that hydration did not return, with
// the fields the feed card carries. The card has no permalink, so it is built
// from the subreddit and the id, as Reddit writes it.
func fromSummary(s model.PostSummary, bodyCut int) Post {
	body, cut := tools.Cut(s.Preview, bodyCut)
	permalink := ""
	if s.SubredditName != "" && s.ID != "" {
		permalink = "/r/" + s.SubredditName + "/comments/" + strings.TrimPrefix(s.ID, "t3_") + "/"
	}
	return Post{
		Permalink:     permalink,
		ID:            s.ID,
		Title:         s.Title,
		Author:        s.Author,
		Subreddit:     s.SubredditName,
		CreatedAt:     timeString(s.CreatedAt),
		Score:         s.Score.Int64(),
		NumComments:   s.CommentCount.Int64(),
		URL:           s.LinkURL,
		NSFW:          s.HasIndicator("NSFW"),
		Body:          body,
		BodyTruncated: cut,
	}
}

package reddit

import (
	"context"
	"errors"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/search"
	"github.com/CappyT/go-reddit/subreddits"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	searchPosts       = "posts"
	searchComments    = "comments"
	searchCommunities = "communities"
	searchPeople      = "people"
)

type searchIn struct {
	Common
	Query     string `json:"query" jsonschema:"text to search for"`
	Type      string `json:"type" jsonschema:"what to search for"`
	Subreddit string `json:"subreddit,omitempty" jsonschema:"only this subreddit; posts and comments only"`
	TimeRange string `json:"time_range,omitempty" jsonschema:"only items from this period; posts and comments only"`
	Sort      string `json:"sort,omitempty" jsonschema:"result order; posts and comments only"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of the previous page; not for communities"`
}

// searchOut holds the items of the searched type only.
type searchOut struct {
	Type          string       `json:"type"`
	Posts         []Post       `json:"posts,omitempty"`
	Comments      []CommentHit `json:"comments,omitempty"`
	Communities   []Community  `json:"communities,omitempty"`
	People        []Person     `json:"people,omitempty"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

// searchToken is the page token of reddit_search. It binds the cursor to the
// query that returned it.
type searchToken struct {
	Type      string `json:"t"`
	Query     string `json:"q"`
	Subreddit string `json:"r,omitempty"`
	TimeRange string `json:"w,omitempty"`
	Sort      string `json:"o,omitempty"`
	After     string `json:"a"`
}

func (a *Adapter) searchTool() server.Tool {
	shape := func(tool *mcp.Tool) {
		s := schemaFor[searchIn]()
		s.Properties["type"].Enum = []any{searchPosts, searchComments, searchCommunities, searchPeople}
		s.Properties["time_range"].Enum = []any{"hour", "day", "week", "month", "year", "all"}
		s.Properties["sort"].Enum = []any{"relevance", "top", "new", "hot", "comments"}
		tool.InputSchema = s
	}
	return addTool(a, "reddit_search",
		"Search Reddit for posts, comments, communities or people. Subreddit, time_range and sort apply to posts and comments only; communities take no sort and no page token.",
		shape, a.search)
}

// searchOptions validates the arguments against the type and maps them to
// go-reddit's search options.
func searchOptions(in searchIn) (search.Options, error) {
	var opts search.Options
	if in.Query == "" {
		return opts, tools.Invalid("query is required")
	}
	switch in.Type {
	case searchPosts, searchComments:
	case searchCommunities:
		if in.PageToken != "" {
			return opts, tools.Invalid("communities have no page_token")
		}
		fallthrough
	case searchPeople:
		if in.Subreddit != "" || in.TimeRange != "" || in.Sort != "" {
			return opts, tools.Invalid("subreddit, time_range and sort apply to posts and comments only")
		}
		return opts, nil
	default:
		return opts, tools.Invalid("type must be posts, comments, communities or people")
	}
	if in.Subreddit != "" {
		f, err := search.Subreddit(in.Subreddit)
		if err != nil {
			return opts, tools.Invalid("subreddit is empty")
		}
		opts.Filters = append(opts.Filters, f)
	}
	if in.TimeRange != "" {
		frame, err := model.ParseSearchTimeFrame(in.TimeRange)
		if err != nil {
			return opts, tools.Invalid("time_range must be hour, day, week, month, year or all")
		}
		f, err := search.TimeRange(frame)
		if err != nil {
			return opts, tools.Invalid(err.Error())
		}
		opts.Filters = append(opts.Filters, f)
	}
	if in.Sort != "" {
		sort, err := model.ParseSearchSort(in.Sort)
		if err != nil {
			return opts, tools.Invalid("sort must be relevance, top, new, hot or comments")
		}
		opts.Sort = sort
	}
	return opts, nil
}

func (a *Adapter) search(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	out := searchOut{Type: in.Type}
	opts, err := searchOptions(in)
	if err != nil {
		return out, err
	}
	query := searchToken{Type: in.Type, Query: in.Query, Subreddit: in.Subreddit, TimeRange: in.TimeRange, Sort: in.Sort}
	if in.PageToken != "" {
		var tok searchToken
		if err := tools.DecodePageToken(in.PageToken, &tok); err != nil {
			return out, err
		}
		after := tok.After
		tok.After = ""
		if tok != query || after == "" {
			return out, tools.Invalid("page_token belongs to another search")
		}
		opts.After = after
	}
	next := func(after string, more bool) {
		if more && after != "" {
			tok := query
			tok.After = after
			out.NextPageToken = tools.EncodePageToken(tok)
		}
	}
	cut := a.limits.BodyCut

	switch in.Type {
	case searchPosts:
		var page *search.PostPage
		err = c.do(ctx, "SearchPosts", func(ctx context.Context, gc *gql.Client) (err error) {
			page, err = search.Posts(ctx, gc, in.Query, opts)
			return err
		})
		if err != nil {
			return out, err
		}
		for _, p := range page.Items {
			if p.IsNsfw && !c.nsfw {
				continue
			}
			out.Posts = append(out.Posts, newPost(p, cut))
		}
		next(page.After, page.HasNextPage)
	case searchComments:
		var page *search.CommentPage
		err = c.do(ctx, "SearchComments", func(ctx context.Context, gc *gql.Client) (err error) {
			page, err = search.Comments(ctx, gc, in.Query, opts)
			return err
		})
		if err != nil {
			return out, err
		}
		for _, h := range page.Items {
			if h.PostInfo != nil && h.PostInfo.IsNsfw && !c.nsfw {
				continue
			}
			out.Comments = append(out.Comments, newCommentHit(h, cut))
		}
		next(page.After, page.HasNextPage)
	case searchPeople:
		var page *search.PeoplePage
		err = c.do(ctx, "SearchPeople", func(ctx context.Context, gc *gql.Client) (err error) {
			page, err = search.People(ctx, gc, in.Query, opts)
			return err
		})
		if err != nil {
			return out, err
		}
		for _, r := range page.Items {
			if r.Profile != nil && r.Profile.IsNsfw && !c.nsfw {
				continue
			}
			out.People = append(out.People, newPerson(r))
		}
		next(page.After, page.HasNextPage)
	case searchCommunities:
		out.Communities, err = a.searchCommunities(ctx, c, in.Query)
	}
	return out, err
}

// maxCommunityHits bounds the lookups of one community search: each hit costs
// one request, and the burst must hold the whole search.
const maxCommunityHits = 10

// searchCommunities completes each hit with SubredditInfoByName, the only
// lookup that returns isNsfw: CommunitySearch and SubredditsInfoByIds do not.
// A hit whose lookup finds nothing has an unknown NSFW flag, so it stays only
// with include_nsfw.
func (a *Adapter) searchCommunities(ctx context.Context, c *call, query string) ([]Community, error) {
	var hits []model.Community
	err := c.do(ctx, "CommunitySearch", func(ctx context.Context, gc *gql.Client) (err error) {
		hits, err = search.Communities(ctx, gc, query)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := []Community{}
	for _, h := range hits[:min(len(hits), maxCommunityHits)] {
		if h.Name == "" {
			continue
		}
		var sub *model.Subreddit
		err := c.do(ctx, "SubredditInfoByName", func(ctx context.Context, gc *gql.Client) (err error) {
			sub, err = subreddits.Get(ctx, gc, h.Name)
			return err
		})
		_, notFound := errors.AsType[*model.NotFoundError](err)
		_, unavailable := errors.AsType[*model.UnavailableError](err)
		switch {
		case err == nil:
			if sub.IsNsfw && !c.nsfw {
				continue
			}
			out = append(out, newCommunity(*sub))
		case notFound || unavailable:
			if c.nsfw {
				out = append(out, newCommunity(model.Subreddit{Name: h.Name, PublicDescriptionText: h.Description, SubscribersCount: h.SubscriberCount}))
			}
		default:
			return nil, err
		}
	}
	return out, nil
}

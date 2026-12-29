package reddit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/posts"
	"github.com/CappyT/go-reddit/subreddits"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type wikiIn struct {
	Common
	Subreddit string `json:"subreddit" jsonschema:"subreddit name, with or without the r/ prefix"`
	Page      string `json:"page,omitempty" jsonschema:"path of the page to read; without it the result lists the pages"`
	Offset    int    `json:"offset,omitzero" jsonschema:"character offset into the page; default 0"`
}

// WikiPage is one entry of the page list of a wiki.
type WikiPage struct {
	Path  string `json:"path" reddit:"WikiPageNode.Path"`
	Depth int64  `json:"depth" reddit:"WikiPageNode.Depth"`
}

// wikiOut holds Pages for a page list, and the other fields for one page. An
// empty list and an empty body stay in the result.
type wikiOut struct {
	Pages      []WikiPage `json:"pages,omitzero"`
	Path       string     `json:"path,omitempty"`
	Body       *string    `json:"body,omitempty"`
	NextOffset int        `json:"next_offset,omitzero"`
	RevisedAt  string     `json:"revised_at,omitempty" reddit:"WikiPage.Revision.RevisedAt"`
	Untrusted  bool       `json:"untrusted"`
}

func (a *Adapter) wikiTool() server.Tool {
	return addTool(a, "reddit_get_wiki",
		"List the pages of a subreddit's wiki, or read one page as markdown when page is set. When next_offset is set, read on with offset set to next_offset."+untrustedNote,
		nil, getWiki)
}

func getWiki(ctx context.Context, c *call, in wikiIn) (wikiOut, error) {
	path := strings.TrimSpace(in.Page)
	if in.Offset < 0 {
		return wikiOut{}, tools.Invalid("offset must be 0 or more")
	}
	if in.Offset > 0 && path == "" {
		return wikiOut{}, tools.Invalid("offset applies only with page")
	}
	// SubredditWiki does not select the NSFW flag.
	if !c.nsfw {
		if _, err := c.subreddit(ctx, in.Subreddit); err != nil {
			return wikiOut{}, err
		}
	}
	var wiki *model.Wiki
	err := c.do(ctx, "SubredditWiki", func(ctx context.Context, gc *gql.Client) (err error) {
		wiki, err = subreddits.WikiOf(ctx, gc, in.Subreddit, path, subreddits.WikiOptions{Page: path != "", PageContent: path != ""})
		return err
	})
	if un, ok := errors.AsType[*model.UnavailableError](err); ok {
		return wikiOut{}, c.unavailableSubreddit(ctx, in.Subreddit, un)
	}
	if err != nil {
		return wikiOut{}, err
	}
	if path == "" {
		return wikiIndex(in.Subreddit, wiki.Index())
	}

	what := fmt.Sprintf("wiki page %q of subreddit %q", path, in.Subreddit)
	page := wiki.Page()
	if page == nil {
		return wikiOut{}, &tools.Error{Code: tools.CodeNotFound, Msg: what + " not found"}
	}
	if err := wikiStatus(page.Status, what); err != nil {
		return wikiOut{}, err
	}
	text := ""
	if page.Content != nil && page.Content.Richtext != "" {
		err := c.do(ctx, "MarkdownFromRtjson", func(ctx context.Context, gc *gql.Client) (err error) {
			text, err = posts.Markdown(ctx, gc, json.RawMessage(page.Content.Richtext))
			return err
		})
		if err != nil {
			return wikiOut{}, err
		}
	}
	body, cut := tools.Cut(tools.Skip(text, in.Offset), c.a.limits.BodyCut)
	out := wikiOut{Path: path, Body: &body, Untrusted: true}
	if cut {
		out.NextOffset = in.Offset + utf8.RuneCountInString(body)
	}
	if page.Revision != nil {
		out.RevisedAt = timeString(page.Revision.RevisedAt)
	}
	return out, nil
}

func wikiIndex(subreddit string, index *model.WikiIndex) (wikiOut, error) {
	what := fmt.Sprintf("wiki of subreddit %q", subreddit)
	if index == nil {
		return wikiOut{}, &tools.Error{Code: tools.CodeNotFound, Msg: what + " not found"}
	}
	if err := wikiStatus(index.Status, what); err != nil {
		return wikiOut{}, err
	}
	out := wikiOut{Pages: []WikiPage{}, Untrusted: true}
	for _, n := range index.PageTree {
		if n.IsPagePresent {
			out.Pages = append(out.Pages, WikiPage{Path: n.Path, Depth: n.Depth.Int64()})
		}
	}
	return out, nil
}

// wikiStatus returns the error of a page or an index that Reddit does not
// serve, and nil for a valid one.
func wikiStatus(status, what string) error {
	switch status {
	case "VALID":
		return nil
	case "PAGE_NOT_CREATED", "PAGE_NOT_FOUND":
		return &tools.Error{Code: tools.CodeNotFound, Msg: what + " not found"}
	default:
		return &tools.Error{Code: tools.CodeUnavailable, Msg: what + " is unavailable: " + status}
	}
}

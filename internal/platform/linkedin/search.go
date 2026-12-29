package linkedin

import (
	"context"
	"strings"

	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/search"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	searchTool = "linkedin_search"

	searchPeople    = "people"
	searchCompanies = "companies"
	searchPosts     = "posts"
)

type searchIn struct {
	Common
	Query     string `json:"query" jsonschema:"search text"`
	Type      string `json:"type" jsonschema:"what to search"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments"`
}

// searchOut holds the list of the searched type only.
type searchOut struct {
	Untrusted     bool         `json:"untrusted"`
	Items         []SearchItem `json:"items,omitzero"`
	Posts         []Post       `json:"posts,omitzero"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

// SearchItem is one person or company. Detail is the location of a person or
// the follower count of a company.
type SearchItem struct {
	URN              string `json:"urn,omitempty"`
	ProfileID        string `json:"profile_id,omitempty"`
	Name             string `json:"name,omitempty"`
	Headline         string `json:"headline,omitempty"`
	Detail           string `json:"detail,omitempty"`
	Summary          string `json:"summary,omitempty"`
	SummaryTruncated bool   `json:"summary_truncated,omitzero"`
	URL              string `json:"url,omitempty"`
	Distance         string `json:"distance,omitempty"`
}

func (a *Adapter) searchTool() server.Tool {
	return addTool(a, searchTool, searchDescription,
		map[string][]any{"type": {searchPeople, searchCompanies, searchPosts}}, runSearch)
}

func runSearch(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	if strings.TrimSpace(in.Query) == "" {
		return searchOut{}, tools.Invalid("query is blank")
	}
	tok, err := readPageToken(in.PageToken, searchTool, in.Type, in.Query)
	if err != nil {
		return searchOut{}, err
	}
	if in.Type == searchPosts {
		var page *model.PostPage
		err := c.do(ctx, "search.Posts", func(ctx context.Context, gc *gql.Client) (err error) {
			page, err = search.New(gc).Posts(ctx, in.Query, tok.options())
			return err
		})
		if err != nil {
			return searchOut{}, err
		}
		return searchOut{Untrusted: true, Posts: newPosts(page.Posts, c.a.limits.BodyCut), NextPageToken: tok.next(page.Next)}, nil
	}

	op, find := "search.People", (*search.Client).People
	if in.Type == searchCompanies {
		op, find = "search.Companies", (*search.Client).Companies
	}
	var page *search.EntityPage
	err = c.do(ctx, op, func(ctx context.Context, gc *gql.Client) (err error) {
		page, err = find(search.New(gc), ctx, in.Query, tok.options())
		return err
	})
	if err != nil {
		return searchOut{}, err
	}
	out := searchOut{Untrusted: true, Items: []SearchItem{}, NextPageToken: tok.next(page.Next)}
	for _, e := range page.Entities {
		item := SearchItem{
			URN: e.URN, ProfileID: e.ProfileID, Name: e.Name, Headline: e.Headline,
			Detail: e.Detail, URL: e.URL, Distance: e.Distance,
		}
		item.Summary, item.SummaryTruncated = tools.Cut(e.Summary, c.a.limits.BodyCut)
		out.Items = append(out.Items, item)
	}
	return out, nil
}

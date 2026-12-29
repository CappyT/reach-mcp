package instagram

import (
	"context"
	"net/url"
	"strings"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/model"
	"github.com/CappyT/go-instagram/search"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	searchTool = "instagram_search"

	searchAccounts = "accounts"
	searchHashtags = "hashtags"
)

type searchIn struct {
	Common
	Query     string `json:"query" jsonschema:"search text"`
	Type      string `json:"type" jsonschema:"what to search"`
	PageToken string `json:"page_token,omitempty" jsonschema:"next_page_token of an earlier call with the same arguments; a hashtag search has one page"`
}

// searchOut holds the list of the searched type only.
type searchOut struct {
	Untrusted     bool            `json:"untrusted"`
	Accounts      []SearchAccount `json:"accounts,omitzero"`
	Hashtags      []SearchHashtag `json:"hashtags,omitzero"`
	NextPageToken string          `json:"next_page_token,omitempty"`
}

// SearchAccount is one user that a search found.
type SearchAccount struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	URL      string `json:"url"`
	Verified bool   `json:"verified,omitzero"`
	Private  bool   `json:"private,omitzero"`
	// Followers is absent when Instagram does not send it.
	Followers int `json:"followers,omitzero"`
}

// SearchHashtag is one hashtag that a search found.
type SearchHashtag struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Posts int    `json:"posts"`
}

func (a *Adapter) searchTool() server.Tool {
	return addTool(a, searchTool, searchDescription, map[string][]any{"type": {searchAccounts, searchHashtags}}, runSearch)
}

func runSearch(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	if in.Type == searchHashtags {
		return runHashtagSearch(ctx, c, in)
	}
	if strings.TrimSpace(in.Query) == "" {
		return searchOut{}, tools.Invalid("query is blank")
	}
	tok, err := readPageToken(in.PageToken, searchTool, in.Type, in.Query)
	if err != nil {
		return searchOut{}, err
	}
	var page *search.AccountSerp
	err = c.do(ctx, "search.Accounts", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		page, err = sess.Search().Accounts(ctx, in.Query, tok.RankToken, tok.PageToken)
		return err
	})
	if err != nil {
		return searchOut{}, err
	}
	out := searchOut{Untrusted: true, Accounts: []SearchAccount{}}
	if page.HasMore && page.PageToken != "" {
		tok.RankToken, tok.PageToken = page.RankToken, page.PageToken
		out.NextPageToken = tools.EncodePageToken(tok)
	}
	for _, u := range page.Users {
		out.Accounts = append(out.Accounts, SearchAccount{
			ID: u.PK.String(), Username: u.Username, Name: u.FullName, URL: profileURL(u.Username),
			Verified: u.IsVerified, Private: u.IsPrivate, Followers: int(u.FollowerCount),
		})
	}
	return out, nil
}

func runHashtagSearch(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	query := strings.TrimPrefix(strings.TrimSpace(in.Query), "#")
	switch {
	case query == "":
		return searchOut{}, tools.Invalid("query is blank")
	case in.PageToken != "":
		return searchOut{}, tools.Invalid("a hashtag search has one page")
	}
	var tags []model.Hashtag
	err := c.do(ctx, "hashtags.Search", func(ctx context.Context, sess *goinstagram.Session) (err error) {
		tags, err = sess.Hashtags().Search(ctx, query)
		return err
	})
	if err != nil {
		return searchOut{}, err
	}
	out := searchOut{Untrusted: true, Hashtags: []SearchHashtag{}}
	for _, h := range tags {
		out.Hashtags = append(out.Hashtags, SearchHashtag{
			Name: h.Name, URL: siteURL + "explore/tags/" + url.PathEscape(h.Name) + "/", Posts: int(h.MediaCount),
		})
	}
	return out, nil
}

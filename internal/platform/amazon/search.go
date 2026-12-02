package amazon

import (
	"context"
	"strings"
	"unicode/utf8"

	goamazon "github.com/CappyT/go-amazon"
	"github.com/CappyT/go-amazon/search"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxQueryChars = 200
	maxPage       = 20
)

type searchIn struct {
	Common
	Query string `json:"query" jsonschema:"what to search for, 1 to 200 characters"`
	// Page is a pointer so that an explicit page 0 is refused, not read as the default.
	Page *int `json:"page,omitempty" jsonschema:"result page, 1 to 20; default 1"`
}

// Item is one search result. Its text comes from sellers.
type Item struct {
	ASIN       string  `json:"asin"`
	Title      string  `json:"title"`
	URL        string  `json:"url"`
	Image      string  `json:"image,omitempty"`
	Price      string  `json:"price,omitempty"`
	PriceValue float64 `json:"price_value,omitzero"`
	Rating     float64 `json:"rating,omitzero"`
	Reviews    int     `json:"reviews,omitzero"`
	Delivery   string  `json:"delivery,omitempty"`
	Prime      bool    `json:"prime"`
	Sponsored  bool    `json:"sponsored"`
}

type searchOut struct {
	Marketplace string `json:"marketplace"`
	Query       string `json:"query"`
	Page        int    `json:"page"`
	Items       []Item `json:"items"`
	Untrusted   bool   `json:"untrusted"`
}

func (a *Adapter) searchTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "amazon_search",
		Description: searchDescription,
		Toolset:     toolsetRead,
		Shape: func(t *mcp.Tool) {
			s := server.SchemaFor[searchIn]()
			s.Properties["query"].MinLength = new(1)
			s.Properties["query"].MaxLength = new(maxQueryChars)
			page := s.Properties["page"]
			page.Types, page.Type = nil, "integer"
			page.Minimum = new(1.0)
			page.Maximum = new(float64(maxPage))
			t.InputSchema = s
		},
	}
	return addTool(a, spec, a.search)
}

func (a *Adapter) search(ctx context.Context, c *call, in searchIn) (searchOut, error) {
	query := strings.TrimSpace(in.Query)
	if n := utf8.RuneCountInString(query); n < 1 || n > maxQueryChars {
		return searchOut{}, tools.Invalid("query must be 1 to 200 characters")
	}
	page := 1
	if in.Page != nil {
		page = *in.Page
	}
	if page < 1 || page > maxPage {
		return searchOut{}, tools.Invalid("page must be 1 to 20")
	}
	var res *search.Results
	err := c.do(ctx, func(ctx context.Context, s *goamazon.Session) (err error) {
		res, err = s.Search(ctx, query, search.Page(page))
		return err
	})
	if err != nil {
		return searchOut{}, err
	}
	// An empty page is the end of the results only when Amazon says so. Else
	// the markup changed or a bot check answered with 200.
	if len(res.Items) == 0 && !res.NoResults {
		return searchOut{}, &tools.Error{Code: tools.CodeUpstream, Msg: "amazon returned a search page that the parser does not recognize"}
	}
	out := searchOut{Marketplace: c.acct.marketplace.Designator, Query: query, Page: page, Items: make([]Item, 0, len(res.Items)), Untrusted: true}
	for _, it := range res.Items {
		out.Items = append(out.Items, Item(it))
	}
	return out, nil
}

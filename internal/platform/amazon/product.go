package amazon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	goamazon "github.com/CappyT/go-amazon"
	"github.com/CappyT/go-amazon/api"
	"github.com/CappyT/go-amazon/product"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxImages  = 5
	asinFormat = `^[A-Za-z0-9]{10}$`
)

var asinPattern = regexp.MustCompile(asinFormat)

type productIn struct {
	Common
	ASIN string `json:"asin" jsonschema:"ASIN of the product, 10 letters or digits"`
}

type productOut struct {
	Marketplace          string   `json:"marketplace"`
	ASIN                 string   `json:"asin"`
	Title                string   `json:"title"`
	Brand                string   `json:"brand,omitempty"`
	URL                  string   `json:"url"`
	Price                string   `json:"price,omitempty"`
	PriceValue           float64  `json:"price_value,omitzero"`
	Currency             string   `json:"currency,omitempty"`
	Rating               float64  `json:"rating,omitzero"`
	Reviews              int      `json:"reviews,omitzero"`
	Availability         string   `json:"availability,omitempty"`
	Bullets              []string `json:"bullets"`
	Description          string   `json:"description,omitempty"`
	DescriptionTruncated bool     `json:"description_truncated"`
	Images               []string `json:"images"`
	BoughtLastMonth      string   `json:"bought_last_month,omitempty"`
	Untrusted            bool     `json:"untrusted"`
}

func (a *Adapter) productTool() server.Tool {
	spec := server.ToolSpec{
		Name:        "amazon_get_product",
		Description: getProductDescription,
		Toolset:     toolsetRead,
		Shape: func(t *mcp.Tool) {
			s := server.SchemaFor[productIn]()
			s.Properties["asin"].Pattern = asinFormat
			t.InputSchema = s
		},
	}
	return addTool(a, spec, a.getProduct)
}

func (a *Adapter) getProduct(ctx context.Context, c *call, in productIn) (productOut, error) {
	if !asinPattern.MatchString(in.ASIN) {
		return productOut{}, tools.Invalid("asin must be 10 letters or digits")
	}
	asin := strings.ToUpper(in.ASIN)
	var p *product.Product
	err := c.do(ctx, func(ctx context.Context, s *goamazon.Session) (err error) {
		p, err = s.Product(ctx, asin)
		return err
	})
	if se, ok := errors.AsType[*api.StatusError](err); ok && se.StatusCode == http.StatusNotFound {
		return productOut{}, &tools.Error{Code: tools.CodeNotFound, Msg: fmt.Sprintf("amazon product %q not found on %s", asin, c.acct.marketplace.Domain), Err: err}
	}
	if err != nil {
		return productOut{}, err
	}
	if p.Title == "" {
		return productOut{}, &tools.Error{Code: tools.CodeUpstream, Msg: "amazon returned a product page without a title"}
	}
	desc, cut := tools.Cut(p.Description, a.limits.BodyCut)
	out := productOut{
		Marketplace: c.acct.marketplace.Designator, ASIN: p.ASIN, Title: p.Title, Brand: p.Brand, URL: p.URL,
		Price: p.Price, PriceValue: p.PriceValue, Currency: p.Currency, Rating: p.Rating, Reviews: p.Reviews,
		Availability: p.Availability, Bullets: append([]string{}, p.Bullets...), Description: desc, DescriptionTruncated: cut,
		Images: append([]string{}, p.Images[:min(len(p.Images), maxImages)]...), BoughtLastMonth: p.BoughtLastMonth, Untrusted: true,
	}
	return out, nil
}

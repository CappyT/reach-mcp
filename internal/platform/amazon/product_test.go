package amazon

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
)

const testASIN = "B0F6YV2C32"

func newProductFixture(t *testing.T, limits *config.Limits) *mcpFixture {
	t.Helper()
	f := newMCPFixture(t, limits)
	f.amazon.handle("/gp/aw/d/"+testASIN, okPage(testdata(t, "product.html")))
	return f
}

func TestGetProductReturnsThePage(t *testing.T) {
	f := newProductFixture(t, nil)
	out := callOK[productOut](t, f, "amazon_get_product", map[string]any{"asin": testASIN})
	if out.Marketplace != "IT" || out.ASIN != testASIN || out.URL != "https://www.amazon.it/dp/"+testASIN || !out.Untrusted {
		t.Fatalf("out = %+v", out)
	}
	if !strings.HasPrefix(out.Title, "Ninja Dual Zone MAX") || out.Brand != "Ninja" {
		t.Errorf("title %q, brand %q", out.Title, out.Brand)
	}
	if out.Price != "229,99 €" || out.PriceValue != 229.99 || out.Currency != "€" || out.Rating != 4.7 || out.Reviews != 9836 {
		t.Errorf("price %q %v %q, rating %v, reviews %d", out.Price, out.PriceValue, out.Currency, out.Rating, out.Reviews)
	}
	if out.Availability != "Disponibilità immediata" || len(out.Bullets) != 6 || out.Description == "" || out.BoughtLastMonth == "" {
		t.Errorf("availability %q, bullets %d, description %d chars, bought %q", out.Availability, len(out.Bullets), len(out.Description), out.BoughtLastMonth)
	}
	if out.DescriptionTruncated {
		t.Error("description_truncated is true under the default body_cut")
	}
	if reqs := f.amazon.sent(); len(reqs) != 1 || reqs[0].Path != "/gp/aw/d/"+testASIN {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestGetProductUppercasesTheASIN(t *testing.T) {
	f := newProductFixture(t, nil)
	out := callOK[productOut](t, f, "amazon_get_product", map[string]any{"asin": strings.ToLower(testASIN)})
	if out.ASIN != testASIN {
		t.Errorf("asin = %q", out.ASIN)
	}
	if reqs := f.amazon.sent(); len(reqs) != 1 || reqs[0].Path != "/gp/aw/d/"+testASIN {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestGetProductKeepsFiveImages(t *testing.T) {
	f := newProductFixture(t, nil)
	out := callOK[productOut](t, f, "amazon_get_product", map[string]any{"asin": testASIN})
	// The fixture page holds 7 images.
	if len(out.Images) != 5 {
		t.Errorf("images = %d, want 5: %v", len(out.Images), out.Images)
	}
}

func TestGetProductCutsALongDescription(t *testing.T) {
	limits := testLimits()
	limits.BodyCut = 100
	f := newProductFixture(t, &limits)
	out := callOK[productOut](t, f, "amazon_get_product", map[string]any{"asin": testASIN})
	if n := len([]rune(out.Description)); n != 100 || !out.DescriptionTruncated {
		t.Errorf("description %d chars, truncated %v", n, out.DescriptionTruncated)
	}
}

func TestGetProductReportsAMissingProduct(t *testing.T) {
	f := newProductFixture(t, nil)
	f.amazon.handle("/gp/aw/d/B000000000", status(404))
	text, failed := f.callTool(t, "amazon_get_product", map[string]any{"asin": "B000000000"})
	if !failed || text != `not_found: amazon product "B000000000" not found on amazon.it` {
		t.Fatalf("failed %v, text %q", failed, text)
	}
	if text, failed := f.callTool(t, "amazon_get_product", map[string]any{"asin": testASIN}); failed {
		t.Errorf("the Account was held after a 404: %s", text)
	}
}

func TestGetProductPageWithoutATitleIsAnError(t *testing.T) {
	f := newProductFixture(t, nil)
	f.amazon.handle("/gp/aw/d/B0AAAAAAAA", okPage(testdata(t, "search_empty.html")))
	text, failed := f.callTool(t, "amazon_get_product", map[string]any{"asin": "B0AAAAAAAA"})
	if !failed || text != "upstream: amazon returned a product page without a title" {
		t.Fatalf("failed %v, text %q", failed, text)
	}
}

func TestGetProductRefusesABadASINBeforeItSendsAnything(t *testing.T) {
	f := newProductFixture(t, nil)
	for name, asin := range map[string]string{
		"9 characters":  "B0F6YV2C3",
		"11 characters": "B0F6YV2C32X",
		"punctuation":   "B0F6YV2C3-",
		"padding":       " B0F6YV2C32",
		"empty":         "",
		"non-ASCII":     "B0F6YV2C3à",
	} {
		_, err := f.a.getProduct(t.Context(), f.call("amazon_get_product"), productIn{ASIN: asin})
		if err == nil || !strings.HasPrefix(err.Error(), "invalid_argument: ") {
			t.Errorf("%s: err = %v", name, err)
		}
		// The MCP SDK refuses a value outside the input schema before the handler runs.
		if text, failed := f.callTool(t, "amazon_get_product", map[string]any{"asin": asin}); !failed {
			t.Errorf("%s: no error, text %q", name, text)
		}
	}
	if n := f.amazon.count(); n != 0 {
		t.Errorf("%d requests reached the storefront", n)
	}
}

package amazon

import (
	"net/url"
	"strings"
	"testing"
)

func newSearchFixture(t *testing.T) *mcpFixture {
	t.Helper()
	f := newMCPFixture(t, nil)
	f.amazon.handle("/s", okPage(testdata(t, "search.html")))
	return f
}

func TestSearchReturnsTheItemsOfThePage(t *testing.T) {
	f := newSearchFixture(t)
	out := callOK[searchOut](t, f, "amazon_search", map[string]any{"query": "  friggitrice ad aria "})
	if out.Marketplace != "IT" || out.Query != "friggitrice ad aria" || out.Page != 1 || !out.Untrusted {
		t.Fatalf("out = %+v", out)
	}
	if len(out.Items) != 6 {
		t.Fatalf("items = %d, want 6", len(out.Items))
	}
	for _, it := range out.Items {
		if len(it.ASIN) != 10 || it.Title == "" || it.Image == "" || it.URL != "https://www.amazon.it/dp/"+it.ASIN || it.Price == "" || it.PriceValue == 0 {
			t.Errorf("item = %+v", it)
		}
	}
	first := out.Items[0]
	if first.ASIN != "B0DWSLJ7HQ" || first.Price != "101,99 €" || first.PriceValue != 101.99 || first.Rating != 4.6 || !first.Sponsored {
		t.Errorf("first = %+v", first)
	}
	if out.Items[2].Sponsored {
		t.Errorf("item 2 = %+v, want an organic result", out.Items[2])
	}
	reqs := f.amazon.sent()
	if len(reqs) != 1 || reqs[0].Path != "/s" || reqs[0].Query.Get("k") != "friggitrice ad aria" || reqs[0].Query.Has("page") {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestSearchAsksForThePageNumber(t *testing.T) {
	f := newSearchFixture(t)
	out := callOK[searchOut](t, f, "amazon_search", map[string]any{"query": "friggitrice", "page": 2})
	if out.Page != 2 {
		t.Errorf("page = %d", out.Page)
	}
	if reqs := f.amazon.sent(); len(reqs) != 1 || reqs[0].Query.Get("page") != "2" {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestSearchPageWithTheNoResultsMessageIsAnEmptyPage(t *testing.T) {
	f := newSearchFixture(t)
	f.amazon.handle("/s", okPage(testdata(t, "search_noresults.html")))
	text, failed := f.callTool(t, "amazon_search", map[string]any{"query": "xqzjvkwplmzzqx qwpzlk"})
	if failed || !strings.Contains(text, `"items":[]`) || !strings.Contains(text, `"untrusted":true`) {
		t.Fatalf("failed %v, text %s", failed, text)
	}
}

func TestSearchPageWithoutItemsAndWithoutTheMessageIsAnError(t *testing.T) {
	f := newSearchFixture(t)
	f.amazon.handle("/s", okPage(testdata(t, "search_empty.html")))
	text, failed := f.callTool(t, "amazon_search", map[string]any{"query": "friggitrice"})
	if !failed || text != "upstream: amazon returned a search page that the parser does not recognize" {
		t.Fatalf("failed %v, text %q", failed, text)
	}
}

func TestSearchRefusesBadArgumentsBeforeItSendsAnything(t *testing.T) {
	f := newSearchFixture(t)
	for name, in := range map[string]searchIn{
		"blank query":    {Query: " \t "},
		"201 characters": {Query: strings.Repeat("a", 201)},
		"201 letters":    {Query: strings.Repeat("à", 201)},
		"page 0":         {Query: "friggitrice", Page: new(0)},
		"page 21":        {Query: "friggitrice", Page: new(21)},
		"page -1":        {Query: "friggitrice", Page: new(-1)},
	} {
		_, err := f.a.search(t.Context(), f.call("amazon_search"), in)
		if err == nil || !strings.HasPrefix(err.Error(), "invalid_argument: ") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// The MCP SDK refuses a value outside the input schema before the handler runs.
	for name, args := range map[string]map[string]any{
		"blank query":    {"query": " "},
		"empty query":    {"query": ""},
		"201 characters": {"query": strings.Repeat("a", 201)},
		"page 0":         {"query": "friggitrice", "page": 0},
		"page 21":        {"query": "friggitrice", "page": 21},
	} {
		if text, failed := f.callTool(t, "amazon_search", args); !failed {
			t.Errorf("%s: no error, text %q", name, text)
		}
	}
	if n := f.amazon.count(); n != 0 {
		t.Errorf("%d requests reached the storefront", n)
	}
}

func TestSearchAcceptsTheLimitsOfTheBounds(t *testing.T) {
	f := newSearchFixture(t)
	for name, args := range map[string]map[string]any{
		"200 letters": {"query": strings.Repeat("à", 200)},
		"page 20":     {"query": "friggitrice", "page": 20},
		"page 1":      {"query": "friggitrice", "page": 1},
	} {
		if text, failed := f.callTool(t, "amazon_search", args); failed {
			t.Errorf("%s: %s", name, text)
		}
	}
	if n := f.amazon.count(); n != 3 {
		t.Errorf("requests = %d, want 3", n)
	}
}

func TestSearchOfABlockedAccountSendsNothing(t *testing.T) {
	f := newSearchFixture(t)
	f.amazon.handleFunc("/s", func(url.Values) reply { return status(503) })
	text, failed := f.callTool(t, "amazon_search", map[string]any{"query": "friggitrice"})
	if !failed || !strings.HasPrefix(text, "rate_limited: retry after ") {
		t.Fatalf("failed %v, text %q", failed, text)
	}
	n := f.amazon.count()
	if text, failed := f.callTool(t, "amazon_search", map[string]any{"query": "friggitrice"}); !failed || !strings.HasPrefix(text, "rate_limited: ") || f.amazon.count() != n {
		t.Errorf("second call: failed %v, text %q, requests %d -> %d", failed, text, n, f.amazon.count())
	}
}

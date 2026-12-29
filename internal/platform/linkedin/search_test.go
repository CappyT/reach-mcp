package linkedin

import "testing"

func TestSearchPeople(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qSearch, fixture(t, "people.json"))
	var page searchOut
	h.result(t, searchTool, map[string]any{"query": "go", "type": "people"}, &page)
	want := SearchItem{
		URN: "urn:li:member:1001", ProfileID: ownID, Name: "Fake text 2", Headline: "Fake text 3", Detail: "Fake text 6",
		URL: "https://www.linkedin.com/in/fake-7", Distance: "DISTANCE_2",
	}
	if !page.Untrusted || len(page.Items) != 2 || page.Items[0] != want || page.Posts != nil {
		t.Errorf("page = %+v, want first %+v", page, want)
	}
	for name, args := range map[string]map[string]any{
		"another query": {"query": "rust", "type": "people"},
		"another type":  {"query": "go", "type": "companies"},
	} {
		t.Run(name, func(t *testing.T) {
			args["page_token"] = page.NextPageToken
			h.refusedUnsent(t, searchTool, args)
		})
	}
}

func TestSearchCompanies(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qSearch, fixture(t, "companies.json"))
	var page searchOut
	h.result(t, searchTool, map[string]any{"query": "cloud", "type": "companies"}, &page)
	if len(page.Items) != 2 || page.Items[0].URN != "urn:li:company:2001" || page.Items[0].Summary != "Fake text 4" {
		t.Errorf("page = %+v", page)
	}
}

func TestSearchPosts(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qSearch, fixture(t, "search_posts.json"))
	var page searchOut
	h.result(t, searchTool, map[string]any{"query": "cloud", "type": "posts"}, &page)
	if len(page.Posts) != 4 || page.Items != nil {
		t.Fatalf("page = %+v", page)
	}
	for i, want := range []Media{
		{Kind: "image"},
		{Kind: "article", Title: "Fake text 20", URL: "https://www.linkedin.com/in/fake-22?miniProfileUrn=fake"},
		{Kind: "document", Title: "Fake title 37", Pages: 46},
		{Kind: "linkedInVideo", DurationSeconds: 64},
	} {
		if got := page.Posts[i].Media; got == nil || *got != want {
			t.Errorf("media %d = %+v, want %+v", i, got, want)
		}
	}
}

func TestSearchWithoutResults(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qSearch, reply{status: 200, body: `{"data":{"searchDashClustersByAll":{"elements":[]}}}`})
	h.wantJSON(t, searchTool, map[string]any{"query": "go", "type": "people"}, `{"untrusted": true, "items": []}`)
	h.wantJSON(t, searchTool, map[string]any{"query": "go", "type": "posts"}, `{"untrusted": true, "posts": []}`)
}

func TestSearchRefusesABlankQuery(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.refusedUnsent(t, searchTool, map[string]any{"query": " ", "type": "people"})
}

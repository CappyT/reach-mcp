package reddit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

const (
	wikiTool   = "reddit_get_wiki"
	wikiOp     = "SubredditWiki"
	markdownOp = "MarkdownFromRtjson"
)

const wikiIndexJSON = `"index":{"__typename":"SubredditWikiIndex","status":"VALID","pageTree":[
	{"__typename":"SubredditWikiPageNode","name":"index","path":"index","depth":0,"isPagePresent":true,"parent":null},
	{"__typename":"SubredditWikiPageNode","name":"guides","path":"guides","depth":0,"isPagePresent":false,"parent":null},
	{"__typename":"SubredditWikiPageNode","name":"install","path":"guides/install","depth":1,"isPagePresent":true,"parent":"guides"}]}`

// wikiAnswer is a SubredditWiki answer that holds the given wiki members.
func wikiAnswer(members string) reddittest.Response {
	return reddittest.Response{Body: `{"data":{"subredditInfoByName":{"__typename":"Subreddit","id":"t5_2rc7j","name":"golang",
		"styles":{"icon":null},"isSubscribed":false,"wiki":{` + members + `}}}}`}
}

// wikiPageAnswer is a SubredditWiki answer with one page.
func wikiPageAnswer(status, content string) reddittest.Response {
	return wikiAnswer(wikiIndexJSON + `,"page":{"__typename":"SubredditWikiPage","name":"faq","status":"` + status + `","content":` + content + `,
		"revision":{"authorInfo":{"__typename":"Redditor","id":"t2_alice","name":"alice"},"revisedAt":"2026-10-01T08:00:00.000000+0000"}}`)
}

const wikiContent = `{"__typename":"Content","richtext":"{\"document\":[]}"}`

func wikiHarness(t *testing.T, wiki reddittest.Response) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 20, (*Adapter).wikiTool)
	h.importJDoe42(t)
	h.fake.SetOperation(subredditInfoOp, testdataResponse(t, "subreddit/golang.json"))
	h.fake.SetOperation(wikiOp, wiki)
	return h
}

func TestWikiPageList(t *testing.T) {
	h := wikiHarness(t, wikiAnswer(wikiIndexJSON))

	var out wikiOut
	h.result(t, wikiTool, map[string]any{"subreddit": "golang"}, &out)
	if want := []WikiPage{{Path: "index"}, {Path: "guides/install", Depth: 1}}; !reflect.DeepEqual(out.Pages, want) {
		t.Errorf("pages = %+v, want %+v", out.Pages, want)
	}
	if out.Body != nil {
		t.Errorf("a page list holds a body %q", *out.Body)
	}
}

func TestWikiLongPageInParts(t *testing.T) {
	h := wikiHarness(t, wikiPageAnswer("VALID", wikiContent))
	h.a.limits.BodyCut = 4
	const full = "\u00e0bcdefgh\u00ec"
	h.fake.SetOperation(markdownOp, reddittest.Response{Body: `{"data":{"markdownFromRtjson":"` + full + `"}}`})

	joined, offset, parts := "", 0, 0
	for {
		var out wikiOut
		h.result(t, wikiTool, map[string]any{"subreddit": "golang", "page": "faq", "offset": offset}, &out)
		parts++
		if out.Path != "faq" || out.RevisedAt != "2026-10-01T08:00:00Z" || out.Body == nil {
			t.Fatalf("part %d = %+v", parts, out)
		}
		joined += *out.Body
		if out.NextOffset == 0 {
			break
		}
		if out.NextOffset <= offset {
			t.Fatalf("next_offset %d after offset %d", out.NextOffset, offset)
		}
		offset = out.NextOffset
	}
	if joined != full || parts != 3 {
		t.Errorf("%d parts join to %q, want 3 parts of %q", parts, joined, full)
	}
	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(wikiOp), &vars); err != nil || vars["pageName"] != "faq" || vars["includePageContent"] != true {
		t.Errorf("variables = %v (%v), want the content of page faq", vars, err)
	}

	text, isErr := h.callTool(t, wikiTool, map[string]any{"subreddit": "golang", "page": "faq", "offset": 99})
	if isErr || !strings.Contains(text, `"body":""`) || strings.Contains(text, "next_offset") {
		t.Errorf("an offset past the end = %s, want an empty body and no next_offset", text)
	}
}

func TestWikiEmptyPage(t *testing.T) {
	for _, content := range []string{`null`, `{"__typename":"Content","richtext":null}`} {
		h := wikiHarness(t, wikiPageAnswer("VALID", content))
		text, isErr := h.callTool(t, wikiTool, map[string]any{"subreddit": "golang", "page": "faq"})
		if isErr || !strings.Contains(text, `"body":""`) {
			t.Errorf("content %s = %s, want an empty body", content, text)
		}
		if n := h.fake.Calls(markdownOp); n != 0 {
			t.Errorf("content %s sent %d conversions", content, n)
		}
	}
}

func TestWikiStatus(t *testing.T) {
	page := map[string]any{"subreddit": "golang", "page": "faq"}
	index := map[string]any{"subreddit": "golang"}
	for _, tc := range []struct {
		name   string
		answer reddittest.Response
		args   map[string]any
		code   string
	}{
		{"page not created", wikiPageAnswer("PAGE_NOT_CREATED", "null"), page, tools.CodeNotFound},
		{"page not found", wikiPageAnswer("PAGE_NOT_FOUND", "null"), page, tools.CodeNotFound},
		{"no page in the answer", wikiAnswer(wikiIndexJSON + `,"page":null`), page, tools.CodeNotFound},
		{"no index in the answer", wikiAnswer(`"index":null`), index, tools.CodeNotFound},
		{"wiki off, page", wikiPageAnswer("WIKI_DISABLED", "null"), page, tools.CodeUnavailable},
		{"wiki off, index", wikiAnswer(`"index":{"status":"WIKI_DISABLED","pageTree":null}`), index, tools.CodeUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := wikiHarness(t, tc.answer).toolError(t, wikiTool, tc.args, tc.code)
			if tc.code == tools.CodeUnavailable && !strings.Contains(text, "WIKI_DISABLED") {
				t.Errorf("text %q does not name the status", text)
			}
		})
	}
}

func TestWikiRefusedConversion(t *testing.T) {
	h := wikiHarness(t, wikiPageAnswer("VALID", wikiContent))
	h.fake.SetOperation(markdownOp, reddittest.Response{Body: `{"errors":[{"message":"INVALID_INPUT"}],"data":null}`})
	h.toolError(t, wikiTool, map[string]any{"subreddit": "golang", "page": "faq"}, tools.CodeUpstream)
}

func TestWikiRefusesABadOffset(t *testing.T) {
	h := wikiHarness(t, wikiAnswer(wikiIndexJSON))
	calls := h.fake.Requests()
	for _, args := range []map[string]any{
		{"subreddit": "golang", "page": "faq", "offset": -1},
		{"subreddit": "golang", "offset": 5},
	} {
		h.toolError(t, wikiTool, args, tools.CodeInvalidArgument)
	}
	if got := h.fake.Requests() - calls; got != 0 {
		t.Errorf("refused calls sent %d requests", got)
	}
}

func TestWikiOfAnNSFWSubreddit(t *testing.T) {
	h := wikiHarness(t, wikiAnswer(wikiIndexJSON))
	h.fake.SetOperation(subredditInfoOp, testdataResponse(t, "subreddit/nsfw.json"))
	h.toolError(t, wikiTool, map[string]any{"subreddit": "adultplace"}, tools.CodeNotFound)
	if n := h.fake.Calls(wikiOp); n != 0 {
		t.Errorf("wiki read %d times for a hidden subreddit", n)
	}

	calls := h.fake.Calls(subredditInfoOp)
	h.result(t, wikiTool, map[string]any{"subreddit": "adultplace", "include_nsfw": true}, &wikiOut{})
	if n := h.fake.Calls(subredditInfoOp) - calls; n != 0 {
		t.Errorf("the subreddit was read %d times with include_nsfw", n)
	}
}

func TestWikiOfAPrivateSubreddit(t *testing.T) {
	private := testdataResponse(t, "subreddit/private.json")
	h := wikiHarness(t, private)
	h.fake.SetOperation(subredditInfoOp, private)
	h.fake.SetOperation("GetUnavailableSubredditReason", testdataResponse(t, "subreddit/private_reason.json"))
	for _, nsfw := range []bool{false, true} {
		text := h.toolError(t, wikiTool, map[string]any{"subreddit": "closed", "include_nsfw": nsfw}, tools.CodeUnavailable)
		if !strings.Contains(text, "PRIVATE") {
			t.Errorf("include_nsfw %v: text %q lacks the reason", nsfw, text)
		}
	}
}

func TestWikiIsUntrusted(t *testing.T) {
	h := wikiHarness(t, wikiPageAnswer("VALID", wikiContent))
	h.fake.SetOperation(markdownOp, reddittest.Response{Body: `{"data":{"markdownFromRtjson":"text"}}`})
	h.wantUntrusted(t, wikiTool, map[string]any{"subreddit": "golang"})
	h.wantUntrusted(t, wikiTool, map[string]any{"subreddit": "golang", "page": "faq"})
}

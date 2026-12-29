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
	requirementsTool = "reddit_get_post_requirements"
	requirementsOp   = "GetPostRequirements"
	subredditInfoOp  = "SubredditInfoByName"
)

// noRequirements is the answer for a subreddit that sets nothing.
const noRequirements = `{"data":{"subredditInfoById":{"__typename":"Subreddit","postRequirements":{"__typename":"PostRequirements",
	"bodyBlacklistedStrings":[],"bodyRegexes":[],"bodyRequiredStrings":[],"bodyRestrictionPolicy":"NONE",
	"domainBlacklist":[],"domainWhitelist":[],"galleryCaptionsRequirement":"NONE","galleryMaxItems":null,"galleryMinItems":null,
	"galleryUrlsRequirement":"NONE","guidelinesText":null,"isFlairRequired":false,"titleBlacklistedStrings":[],
	"titleRegexes":[],"titleRequiredStrings":[],"titleTextMaxLength":null,"titleTextMinLength":null}}}}`

func requirementsHarness(t *testing.T, body string) *adapterHarness {
	t.Helper()
	h := newAdapterHarness(t, 10, (*Adapter).requirementsTool)
	h.importJDoe42(t)
	h.fake.SetOperation(subredditInfoOp, testdataResponse(t, "subreddit/golang.json"))
	h.fake.SetOperation(requirementsOp, reddittest.Response{Body: body})
	return h
}

func TestPostRequirements(t *testing.T) {
	h := requirementsHarness(t, `{"data":{"subredditInfoById":{"__typename":"Subreddit","postRequirements":{"__typename":"PostRequirements",
		"bodyBlacklistedStrings":["spam"],"bodyRegexes":["^b"],"bodyRequiredStrings":["version"],"bodyRestrictionPolicy":"REQUIRED",
		"domainBlacklist":["bad.example"],"domainWhitelist":["good.example"],"galleryCaptionsRequirement":"REQUIRED",
		"galleryMaxItems":8,"galleryMinItems":2,"galleryUrlsRequirement":"NOT_ALLOWED","guidelinesText":"Search first.",
		"isFlairRequired":true,"titleBlacklistedStrings":["help"],"titleRegexes":["^t"],"titleRequiredStrings":["[go]"],
		"titleTextMaxLength":120,"titleTextMinLength":15}}}}`)

	var got PostRequirements
	h.result(t, requirementsTool, map[string]any{"subreddit": "r/golang"}, &got)

	want := PostRequirements{
		Subreddit: "golang", FlairRequired: true, TitleMinLength: 15, TitleMaxLength: 120,
		TitleRequiredStrings: []string{"[go]"}, TitleBlockedStrings: []string{"help"}, TitleRegexes: []string{"^t"},
		BodyPolicy: "REQUIRED", BodyRequiredStrings: []string{"version"}, BodyBlockedStrings: []string{"spam"}, BodyRegexes: []string{"^b"},
		AllowedDomains: []string{"good.example"}, BlockedDomains: []string{"bad.example"},
		GalleryMinItems: 2, GalleryMaxItems: 8, GalleryCaptions: "REQUIRED", GalleryURLs: "NOT_ALLOWED",
		Guidelines: "Search first.", Untrusted: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requirements = %+v\nwant %+v", got, want)
	}
	var vars map[string]any
	if err := json.Unmarshal(h.fake.LastVariables(requirementsOp), &vars); err != nil || vars["subredditId"] != "t5_2rc7j" {
		t.Errorf("variables = %v (%v), want the id of the subreddit", vars, err)
	}
}

func TestPostRequirementsNotSet(t *testing.T) {
	h := requirementsHarness(t, noRequirements)
	var got map[string]any
	h.result(t, requirementsTool, map[string]any{"subreddit": "golang"}, &got)
	want := map[string]any{"subreddit": "golang", "flair_required": false, "untrusted": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("result = %v, want %v", got, want)
	}
}

func TestPostRequirementsOfAHiddenSubreddit(t *testing.T) {
	h := requirementsHarness(t, noRequirements)
	h.fake.SetOperation(subredditInfoOp, testdataResponse(t, "subreddit/nsfw.json"))
	h.toolError(t, requirementsTool, map[string]any{"subreddit": "adultplace"}, tools.CodeNotFound)

	h.fake.SetOperation(subredditInfoOp, testdataResponse(t, "subreddit/private.json"))
	h.fake.SetOperation("GetUnavailableSubredditReason", testdataResponse(t, "subreddit/private_reason.json"))
	text := h.toolError(t, requirementsTool, map[string]any{"subreddit": "closed"}, tools.CodeUnavailable)
	if !strings.Contains(text, "PRIVATE") {
		t.Errorf("text %q lacks the reason", text)
	}
	if n := h.fake.Calls(requirementsOp); n != 0 {
		t.Errorf("requirements read %d times for a hidden subreddit", n)
	}
}

func TestPostRequirementsAreUntrusted(t *testing.T) {
	requirementsHarness(t, noRequirements).wantUntrusted(t, requirementsTool, map[string]any{"subreddit": "golang"})
}

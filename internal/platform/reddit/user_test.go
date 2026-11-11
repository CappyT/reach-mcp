package reddit

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

func TestUserResult(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("UserProfile", testdataResponse(t, "user/spez.json"))

	var got UserResult
	h.result(t, "reddit_get_user", map[string]any{"name": "u/spez"}, &got)

	want := UserResult{
		Person:      Person{Name: "spez", CreatedAt: "2005-06-06T04:00:00Z", Karma: 940980},
		Title:       "spez",
		Description: "Reddit CEO",
	}
	if got != want {
		t.Errorf("user = %+v, want %+v", got, want)
	}
}

func TestUserNotFound(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("UserProfile", testdataResponse(t, "user/not_found.json"))
	text := h.toolError(t, "reddit_get_user", map[string]any{"name": "nobody"}, tools.CodeNotFound)
	if !strings.Contains(text, "nobody") {
		t.Errorf("text %q does not name the user", text)
	}
}

func TestUserUnavailable(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("UserProfile", testdataResponse(t, "user/deleted.json"))
	h.toolError(t, "reddit_get_user", map[string]any{"name": "gone"}, tools.CodeUnavailable)
}

func TestUserNSFW(t *testing.T) {
	h := profileHarness(t)
	h.fake.SetOperation("UserProfile", testdataResponse(t, "user/nsfw.json"))

	h.toolError(t, "reddit_get_user", map[string]any{"name": "spez"}, tools.CodeNotFound)

	var got UserResult
	h.result(t, "reddit_get_user", map[string]any{"name": "spez", "include_nsfw": true}, &got)
	if got.Name != "spez" || !got.NSFW {
		t.Errorf("result = %+v", got)
	}
}

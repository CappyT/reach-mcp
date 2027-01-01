package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
)

// xReadTools are the X tools of the read Toolset.
var xReadTools = []string{
	"x_get_account_stats", "x_get_feed", "x_get_notifications", "x_get_post", "x_get_post_stats", "x_get_profile",
	"x_get_replies", "x_get_user_posts", "x_search",
}

const xLine = "auth_token=faketokenvalue; ct0=fakecsrfvalue"

// fakeX answers the import and one post.
func fakeX(t *testing.T) *twittertest.Fake {
	f := twittertest.New(t)
	ada := twittertest.User("1", "ada", "Ada")
	f.On("viewerQuery", twittertest.Data("viewer.user_results", ada))
	f.On("TweetResultByRestId", twittertest.Data("tweet_result_by_rest_id", twittertest.Post("100", ada, "Hello steam")))
	return f
}

func TestServeWithX(t *testing.T) {
	h := startServeWith(t, serveSetup{accounts: "[x/brand]", twitter: fakeX(t).Options()})
	cs := h.connect(t)
	var got []string
	for _, name := range allToolNames(t, cs) {
		if strings.HasPrefix(name, "x_") {
			got = append(got, name)
		}
	}
	if !slices.Equal(got, xReadTools) {
		t.Errorf("tools/list = %v, want %v", got, xReadTools)
	}
	post := map[string]any{"post": "100"}
	if text, _ := callText(t, cs, "x_get_post", post); !strings.HasPrefix(text, "needs_import: ") {
		t.Errorf("x_get_post before an import = %s", text)
	}

	o := accountImportOptions{Platform: "x", Account: "brand", AdminSocket: h.socket}
	if err := runAccountImport(t.Context(), o, strings.NewReader("Cookie: "+xLine+"\n"), io.Discard); err != nil {
		t.Fatalf("account import: %v", err)
	}
	if text, failed := callText(t, cs, "x_get_post", post); failed || !strings.Contains(text, `"text":"Hello steam"`) {
		t.Errorf("x_get_post = %s", text)
	}
	if logs := h.logs.String(); strings.Contains(logs, "faketokenvalue") || strings.Contains(logs, "fakecsrfvalue") {
		t.Error("the logs hold a cookie")
	}
}

func TestLocalXAfterAnImport(t *testing.T) {
	dir := t.TempDir()
	deps := serveDeps{twitterOpts: fakeX(t).Options()}
	localImport(t, dir, "x", "brand", xLine, deps)
	cs := startLocal(t, localOptions{Dir: dir, Write: true}, deps)
	names := allToolNames(t, cs)
	for _, want := range append([]string{"x_send_message", "x_create_post", "x_repost", "x_delete_post", "x_update_profile"}, xReadTools...) {
		if !slices.Contains(names, want) {
			t.Errorf("tools/list = %v, without %s", names, want)
		}
	}
	if text, failed := callText(t, cs, "x_get_post", map[string]any{"post": "100"}); failed || !strings.Contains(text, `"text":"Hello steam"`) {
		t.Errorf("x_get_post = %s", text)
	}
}

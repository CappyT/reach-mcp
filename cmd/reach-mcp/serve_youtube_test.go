package main

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/config"
)

// youtubeAccountTools are the YouTube tools of the read Toolset that need an
// Account of the Owner.
var youtubeAccountTools = []string{
	"youtube_get_channel_stats", "youtube_get_feed", "youtube_get_notifications", "youtube_get_video_stats",
	"youtube_list_playlists", "youtube_list_subscriptions",
}

const youtubeLine = "SAPISID=fakesapisidvalue; LOGIN_INFO=fakelogininfo"

// fakeYouTube answers the import, one search and one feed. It fails the test
// when a search carries a cookie.
func fakeYouTube(t *testing.T) http.RoundTripper {
	const (
		signedIn = `{"responseContext":{"mainAppWebResponseContext":{"datasyncId":"1001||","loggedOut":false}},`
		list     = `"contents":{"videoRenderer":{"videoId":"vvvvvvvvvv1","title":{"simpleText":"Steam"}}}}`
	)
	answers := map[string]string{
		"account/accounts_list": `"contents":{"accountItem":{"accountName":{"simpleText":"Ada"},"isSelected":true}}}`,
		"account/account_menu":  `"header":{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"Ada"},"browseEndpoint":{"browseId":"UCaaaaaaaaaaaaaaaaaaaaaa"}}}}`,
		"search":                list,
		"browse":                list,
	}
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		op := strings.TrimPrefix(r.URL.Path, "/youtubei/v1/")
		if signed := r.Header.Get("Cookie") != ""; signed == (op == "search") {
			t.Errorf("%s: cookie sent = %v", op, signed)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(signedIn + answers[op])), Request: r}, nil
	})
}

func TestServeWithYouTube(t *testing.T) {
	h := startServeWith(t, serveSetup{accounts: "[youtube/anonymous, youtube/brand]", youtube: fakeYouTube(t)})
	cs := h.connect(t)
	want := slices.Sorted(slices.Values(slices.Concat(youtubeTools, youtubeAccountTools)))
	if got := allToolNames(t, cs); !slices.Equal(got, want) {
		t.Errorf("tools/list = %v, want %v", got, want)
	}
	if text, failed := callText(t, cs, "youtube_search", map[string]any{"query": "steam"}); failed || !strings.Contains(text, `"title":"Steam"`) {
		t.Errorf("youtube_search before an import = %s", text)
	}
	if text, _ := callText(t, cs, "youtube_get_feed", nil); !strings.HasPrefix(text, "needs_import: ") {
		t.Errorf("youtube_get_feed before an import = %s", text)
	}

	o := accountImportOptions{Platform: "youtube", Account: "brand", AdminSocket: h.socket}
	if err := runAccountImport(t.Context(), o, strings.NewReader("Cookie: "+youtubeLine+"\n"), io.Discard); err != nil {
		t.Fatalf("account import: %v", err)
	}
	if text, failed := callText(t, cs, "youtube_get_feed", nil); failed || !strings.Contains(text, `"title":"Steam"`) {
		t.Errorf("youtube_get_feed = %s", text)
	}
	o.Account = config.AnonymousAccount
	if err := runAccountImport(t.Context(), o, strings.NewReader(youtubeLine), io.Discard); err == nil || !strings.Contains(err.Error(), "HTTP 405") {
		t.Errorf("import of the anonymous account = %v, want HTTP 405", err)
	}
	if logs := h.logs.String(); strings.Contains(logs, "fakesapisidvalue") || strings.Contains(logs, "fakelogininfo") {
		t.Error("the logs hold a cookie")
	}
}

func TestServeWithoutAYouTubeGrantListsNoYouTubeTool(t *testing.T) {
	for _, name := range allToolNames(t, startServe(t).connect(t)) {
		if strings.HasPrefix(name, "youtube_") {
			t.Errorf("tools/list holds %s", name)
		}
	}
}

func TestLocalYouTubeBeforeAndAfterAnImport(t *testing.T) {
	dir := t.TempDir()
	deps := serveDeps{youtubeOpts: []goyoutube.Option{goyoutube.WithHTTPClient(&http.Client{Transport: fakeYouTube(t)})}}
	search := map[string]any{"query": "steam"}

	// Without an Account of the Owner, --write adds no YouTube tool.
	cs := startLocal(t, localOptions{Dir: dir, Write: true}, deps)
	if got := allToolNames(t, cs); !slices.Equal(got, anonymousTools) {
		t.Errorf("tools/list = %v, want %v", got, anonymousTools)
	}
	if text, failed := callText(t, cs, "youtube_search", search); failed {
		t.Errorf("youtube_search = %s", text)
	}

	localImport(t, dir, "youtube", "brand", youtubeLine, deps)
	cs = startLocal(t, localOptions{Dir: dir, Write: true}, deps)
	writes := []string{"youtube_create_comment", "youtube_create_post", "youtube_delete_comment", "youtube_edit_comment"}
	if got, want := allToolNames(t, cs), slices.Sorted(slices.Values(slices.Concat(anonymousTools, youtubeAccountTools, writes))); !slices.Equal(got, want) {
		t.Errorf("tools/list = %v, want %v", got, want)
	}
	if text, failed := callText(t, cs, "youtube_get_feed", nil); failed {
		t.Errorf("youtube_get_feed without an account = %s", text)
	}
	if text, _ := callText(t, cs, "youtube_get_feed", map[string]any{"account": "anonymous"}); !strings.HasPrefix(text, "invalid_argument: youtube_get_feed needs an Account of the Owner") {
		t.Errorf("youtube_get_feed as the anonymous account = %s", text)
	}

	localImport(t, dir, "youtube", "second", youtubeLine, deps)
	cs = startLocal(t, localOptions{Dir: dir}, deps)
	if text, _ := callText(t, cs, "youtube_get_feed", nil); !strings.HasSuffix(text, "one of brand, second") {
		t.Errorf("youtube_get_feed with two accounts = %s", text)
	}
	if text, failed := callText(t, cs, "youtube_search", search); failed {
		t.Errorf("youtube_search with two accounts = %s", text)
	}
}

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
)

var createdPost = reddittest.Response{Body: `{"data":{"createProfilePost":{"ok":true,"post":{"__typename":"ProfilePost","id":"t3_new"}}}}`}

func TestServePostsAfterTheOwnerApprovesThePush(t *testing.T) {
	pushes := make(chan string, 1)
	ntfy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ntfy-secret" {
			t.Errorf("push without the token")
		}
		b, _ := io.ReadAll(r.Body)
		pushes <- string(b)
	}))
	defer ntfy.Close()
	h := startServeWith(t, serveSetup{
		toolsets:  "[read, publish]",
		writes:    "[reddit_create_post]",
		approvals: "approvals:\n  public_url: https://reach.example.test\n  ntfy: {url: \"" + ntfy.URL + "\", topic: reach, token_env: NTFY_TOKEN}",
		getenv:    func(string) string { return "ntfy-secret" },
	})
	h.importJDoe42(t)
	h.fake.SetOperation("CreateProfilePost", createdPost)
	cs := h.connect(t)

	if names := allToolNames(t, cs); !slices.Contains(names, "reddit_create_post") || slices.Contains(names, "reddit_delete") {
		t.Errorf("tools = %v, want reddit_create_post without reddit_delete", names)
	}
	text, isErr := callText(t, cs, "reddit_create_post", map[string]any{"title": "Hello"})
	if isErr || h.fake.Calls("CreateProfilePost") != 0 {
		t.Fatalf("call before the Approval = %q (IsError %v), %d posts", text, isErr, h.fake.Calls("CreateProfilePost"))
	}
	var pending struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(text), &pending); err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(<-pushes, "https://reach.example.test/approvals/")
	if !ok {
		t.Fatal("the push has no link to the approval")
	}
	token := rest[:strings.IndexAny(rest, `/"\`)]
	res, err := http.Post(h.url+"/approvals/"+token+"/approve", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK || h.fake.Calls("CreateProfilePost") != 1 {
		t.Fatalf("approve = %d, %d posts, want one", res.StatusCode, h.fake.Calls("CreateProfilePost"))
	}
	if text, isErr := callText(t, cs, "reach_get_pending_write", map[string]any{"id": pending.ID}); isErr || !strings.Contains(text, "t3_new") {
		t.Errorf("status = %q (IsError %v), want the id of the post", text, isErr)
	}
	if strings.Contains(h.logs.String(), "ntfy-secret") || strings.Contains(h.logs.String(), token) {
		t.Error("the logs hold the ntfy token or the approval token")
	}
}

func TestLocalWritesOnlyWithTheFlag(t *testing.T) {
	fake := reddittest.New(t)
	fake.SetCookieUser("cookie-jdoe42", "JDoe42")
	fake.SetOperation("CreateProfilePost", createdPost)
	deps := serveDeps{redditOpts: fake.Options()}
	dir := t.TempDir()
	localImport(t, dir, "reddit", "JDoe42", "cookie-jdoe42", deps)

	if names := allToolNames(t, startLocal(t, localOptions{Dir: dir}, deps)); slices.Contains(names, "reddit_create_post") {
		t.Error("local without --write lists reddit_create_post")
	}
	cs := startLocal(t, localOptions{Dir: dir, Write: true}, deps)
	if names := allToolNames(t, cs); !slices.Contains(names, "reddit_create_post") {
		t.Errorf("tools = %v, want reddit_create_post", names)
	}
	// The client of startLocal cannot ask the user.
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "reddit_create_post", Arguments: map[string]any{"title": "Hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.HasPrefix(text, "not_approved: ") || fake.Calls("CreateProfilePost") != 0 {
		t.Errorf("call = %q, %d posts, want a refusal", text, fake.Calls("CreateProfilePost"))
	}
}

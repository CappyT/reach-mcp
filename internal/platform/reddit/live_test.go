package reddit

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestLive runs every read tool against Reddit as the Owner's Account. It
// runs only with REACH_LIVE=1. REACH_LIVE_DB keeps the device identity and
// the session between runs. REACH_LIVE_COOKIE_FILE is read only when the
// Account is not stored yet. REACH_LIVE_ACCOUNT names it (default JDoe42).
func TestLive(t *testing.T) {
	if os.Getenv("REACH_LIVE") != "1" {
		t.Skip("set REACH_LIVE=1 to call Reddit")
	}
	dbPath := os.Getenv("REACH_LIVE_DB")
	if dbPath == "" {
		t.Fatal("REACH_LIVE_DB is required")
	}
	account := os.Getenv("REACH_LIVE_ACCOUNT")
	if account == "" {
		account = "JDoe42"
	}

	db, err := store.Open(t.Context(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secrets []string
	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	sessions, err := NewSessions(db, logger, func(v ...string) {
		secrets = append(secrets, v...)
		redactor.Add(v...)
	})
	if err != nil {
		t.Fatal(err)
	}
	if accounts, _ := sessions.ListAccounts(t.Context()); len(accounts) == 0 {
		cookie, err := os.ReadFile(os.Getenv("REACH_LIVE_COOKIE_FILE"))
		if err != nil {
			t.Fatalf("no stored Account and no cookie: %v", err)
		}
		redactor.Add(strings.TrimSpace(string(cookie)))
		if account, err = sessions.ImportAccount(t.Context(), account, strings.TrimSpace(string(cookie))); err != nil {
			t.Fatalf("import: %v", err)
		}
	}

	a, err := NewAdapter(sessions, config.DefaultLimits, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp-live"}, nil)
	grant := access.NewGrant(config.Client{
		Name:     "live",
		Toolsets: []string{"read", "dm"},
		Accounts: []config.AccountRef{{Platform: "reddit", Name: account}},
	})
	for _, tool := range a.Tools() {
		tool.Add(s, grant)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "live"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	call := func(name string, args map[string]any, out any) {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		for _, v := range secrets {
			if v != "" && strings.Contains(text, v) {
				t.Fatalf("%s result holds a secret", name)
			}
		}
		if res.IsError {
			t.Fatalf("%s %v: %s", name, args, text)
		}
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s result: %v", name, err)
		}
		t.Logf("%s %v: %d bytes", name, args, len(text))
	}

	var feed struct {
		Posts []struct {
			ID string `json:"id"`
		} `json:"posts"`
	}
	for _, args := range []map[string]any{
		{"source": "subreddit", "name": "golang", "sort": "top", "time_range": "week"},
		{"source": "popular"},
		{"source": "home"},
		{"source": "user", "name": account},
		{"source": "saved"},
		{"source": "upvoted"},
	} {
		call("reddit_get_feed", args, &feed)
	}
	call("reddit_get_feed", map[string]any{"source": "user", "name": account, "sort": "new", "include_nsfw": true}, &feed)
	if len(feed.Posts) > 0 {
		var stats PostStats
		call("reddit_get_post_stats", map[string]any{"id": feed.Posts[0].ID, "include_trends": true, "include_nsfw": true}, &stats)
	}
	call("reddit_get_feed", map[string]any{"source": "subreddit", "name": "golang"}, &feed)
	if len(feed.Posts) == 0 {
		t.Fatal("r/golang returned no posts")
	}
	postID := feed.Posts[0].ID

	var posts struct {
		Posts []Post `json:"posts"`
	}
	call("reddit_get_posts", map[string]any{"ids": []string{postID}}, &posts)
	if len(posts.Posts) != 1 {
		t.Fatalf("reddit_get_posts returned %d posts", len(posts.Posts))
	}
	var comments struct {
		Comments []Comment `json:"comments"`
	}
	call("reddit_get_comments", map[string]any{"post_id": postID, "max_depth": 2}, &comments)

	var raw map[string]any
	for _, kind := range []string{"posts", "comments", "communities", "people"} {
		call("reddit_search", map[string]any{"query": "golang", "type": kind}, &raw)
	}
	call("reddit_get_subreddit", map[string]any{"name": "golang"}, &raw)
	// Reddit flags many profiles NSFW, the Owner's among them, so the own
	// profile needs include_nsfw.
	call("reddit_get_user", map[string]any{"name": account, "include_nsfw": true}, &raw)
	call("reddit_get_user", map[string]any{"name": "spez"}, &raw)

	var chats conversationsOut
	call("reddit_list_conversations", nil, &chats)
	if len(chats.Conversations) > 0 {
		call("reddit_get_messages", map[string]any{"conversation_id": chats.Conversations[0].ID}, &raw)
	}

	call("reddit_get_inbox", map[string]any{"include_nsfw": true}, &raw)
	call("reddit_list_subscriptions", nil, &raw)
	call("reddit_get_post_requirements", map[string]any{"subreddit": "homeassistant"}, &raw)

	var own userCommentsOut
	call("reddit_get_user_comments", map[string]any{"name": account, "include_nsfw": true}, &own)
	if len(own.Comments) > 0 {
		var stats CommentStats
		call("reddit_get_comment_stats", map[string]any{"id": own.Comments[0].ID, "include_nsfw": true}, &stats)
	}

	var index, first, second wikiOut
	call("reddit_get_wiki", map[string]any{"subreddit": "linux"}, &index)
	if len(index.Pages) == 0 {
		t.Fatal("the wiki of r/linux lists no page")
	}
	call("reddit_get_wiki", map[string]any{"subreddit": "linux", "page": "faq"}, &first)
	if first.NextOffset == 0 {
		t.Fatal("the page faq of r/linux has no second part")
	}
	call("reddit_get_wiki", map[string]any{"subreddit": "linux", "page": "faq", "offset": first.NextOffset}, &second)
}

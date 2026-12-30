package instagram

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// TestLive imports the Owner's cookies and calls every Read tool, about 19
// requests.
// It runs only with REACH_LIVE_INSTAGRAM=1 and reads the Cookie header line
// from REACH_LIVE_INSTAGRAM_COOKIE_FILE. The Account must be a business or
// creator account with a post. It logs which fields the results hold and never
// their text.
func TestLive(t *testing.T) {
	if os.Getenv("REACH_LIVE_INSTAGRAM") != "1" {
		t.Skip("set REACH_LIVE_INSTAGRAM=1 to call Instagram")
	}
	cookie, err := os.ReadFile(os.Getenv("REACH_LIVE_INSTAGRAM_COOKIE_FILE"))
	if err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var secrets []string
	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})))
	sessions, err := NewSessions(db, config.DefaultLimits, logger, func(v ...string) {
		secrets = append(secrets, v...)
		redactor.Add(v...)
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.ImportAccount(t.Context(), "live", string(cookie)); err != nil {
		t.Fatalf("import: %v", err)
	}

	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp-live"}, nil)
	grant := access.NewGrant(config.Client{
		Name:     "live",
		Toolsets: []string{"read", toolsetDM},
		Accounts: []config.AccountRef{{Platform: platform, Name: "live"}},
	})
	for _, tool := range NewAdapter(sessions, config.DefaultLimits, logger).Tools() {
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
		time.Sleep(time.Second)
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
			t.Fatalf("%s: %s", name, text)
		}
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("%s result: %v", name, err)
		}
		var raw any
		if err := json.Unmarshal([]byte(text), &raw); err != nil {
			t.Fatalf("%s result: %v", name, err)
		}
		fields := map[string]int{}
		countFields(fields, "", raw)
		var b strings.Builder
		for _, path := range slices.Sorted(maps.Keys(fields)) {
			fmt.Fprintf(&b, " %s=%d", path, fields[path])
		}
		t.Logf("%s: %d bytes,%s", name, len(text), b.String())
	}

	var raw map[string]any
	var own, posts userPostsOut
	call("instagram_get_profile", nil, &raw)
	call(userPostsTool, nil, &own)
	if len(own.Posts) == 0 {
		t.Fatal("the Account has no post")
	}
	call(postStats, map[string]any{"post": own.Posts[0].URL}, &raw)
	call(accountStats, nil, &raw)
	call(audienceStats, nil, &raw)
	call(notificationsTool, nil, &raw)
	call(searchTool, map[string]any{"query": "design", "type": "hashtags"}, &raw)
	call(searchTool, map[string]any{"query": "instagram", "type": "accounts"}, &raw)

	call(userPostsTool, map[string]any{"user": "instagram"}, &posts)
	i := slices.IndexFunc(posts.Posts, func(p Post) bool { return p.Comments > 0 })
	if i < 0 {
		t.Fatal("the page holds no post with comments")
	}
	post := posts.Posts[i].URL
	var page commentsOut
	call("instagram_get_post", map[string]any{"post": post}, &raw)
	call(commentsTool, map[string]any{"post": post}, &page)
	i = slices.IndexFunc(page.Comments, func(c Comment) bool { return c.ReplyCount > 0 })
	if i < 0 {
		t.Fatal("the page holds no comment with replies")
	}
	call(commentsTool, map[string]any{"post": post, "comment_id": page.Comments[i].ID}, &raw)
	call(commentsTool, map[string]any{"post": post, "page_token": page.NextPageToken}, &raw)
	call(userPostsTool, map[string]any{"user": "instagram", "page_token": posts.NextPageToken}, &raw)

	var box conversationsOut
	call(conversationsTool, nil, &box)
	if len(box.Conversations) == 0 {
		t.Fatal("the Account has no private chat")
	}
	call(messagesTool, map[string]any{"conversation_id": box.Conversations[0].ID}, &raw)
}

// countFields counts the values that are not null at each field path of v.
func countFields(n map[string]int, path string, v any) {
	switch v := v.(type) {
	case nil:
	case map[string]any:
		for name, field := range v {
			countFields(n, strings.TrimPrefix(path+"."+name, "."), field)
		}
	case []any:
		n[path+"[]"] += len(v)
		for _, item := range v {
			countFields(n, path+"[]", item)
		}
	default:
		if !strings.HasSuffix(path, "[]") {
			n[path]++
		}
	}
}

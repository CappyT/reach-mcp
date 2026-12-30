package linkedin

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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// TestLive imports the Owner's cookie and calls every Read tool once, about 15
// requests. It runs only with REACH_LIVE_LINKEDIN=1 and reads the li_at value
// from REACH_LIVE_LINKEDIN_COOKIE_FILE. It logs which fields the results hold
// and never their text.
func TestLive(t *testing.T) {
	if os.Getenv("REACH_LIVE_LINKEDIN") != "1" {
		t.Skip("set REACH_LIVE_LINKEDIN=1 to call LinkedIn")
	}
	cookie, err := os.ReadFile(os.Getenv("REACH_LIVE_LINKEDIN_COOKIE_FILE"))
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

	var feed, own struct {
		Posts []Post `json:"posts"`
	}
	call("linkedin_get_feed", nil, &feed)
	i := slices.IndexFunc(feed.Posts, func(p Post) bool { return p.Comments > 0 })
	if i < 0 {
		t.Fatal("the feed holds no post with comments")
	}
	post := map[string]any{"post": feed.Posts[i].URN}
	var raw map[string]any
	call("linkedin_get_post", post, &raw)
	call("linkedin_get_comments", post, &raw)
	call("linkedin_get_profile", nil, &raw)
	call("linkedin_search", map[string]any{"query": "golang", "type": "people"}, &raw)
	call("linkedin_get_notifications", nil, &raw)
	call("linkedin_get_content_stats", nil, &raw)

	call("linkedin_get_member_posts", nil, &own)
	i = slices.IndexFunc(own.Posts, func(p Post) bool { return p.Impressions != nil && *p.Impressions > 0 })
	if i < 0 {
		t.Fatal("the first page of own posts holds none with impressions")
	}
	call("linkedin_get_post_stats", map[string]any{"post": own.Posts[i].URN, "demographics": "seniority"}, &raw)

	var box conversationsOut
	call(conversationsTool, nil, &box)
	if len(box.Conversations) == 0 {
		t.Fatal("the Account has no private conversation")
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

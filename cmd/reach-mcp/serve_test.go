package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	golinkedin "github.com/CappyT/go-linkedin"
	gotelegram "github.com/CappyT/go-telegram"
	gotwitter "github.com/CappyT/go-twitter"
	goyoutube "github.com/CappyT/go-youtube"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const e2eToken = "e2e-client-token"

// readTools are the Reddit tools of the read Toolset.
var readTools = []string{
	"reddit_get_comment_stats",
	"reddit_get_comments",
	"reddit_get_feed",
	"reddit_get_inbox",
	"reddit_get_post_requirements",
	"reddit_get_post_stats",
	"reddit_get_posts",
	"reddit_get_subreddit",
	"reddit_get_user",
	"reddit_get_user_comments",
	"reddit_get_wiki",
	"reddit_list_subscriptions",
	"reddit_search",
}

type serveHarness struct {
	fake   *reddittest.Fake
	url    string
	socket string
	logs   *syncBuffer
	stop   context.CancelFunc
	done   chan error
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// serveSetup varies the config and the environment of a serve test. The
// zero value serves reddit/JDoe42 only.
type serveSetup struct {
	// mail is the mail section of the config, without a trailing newline.
	mail string
	// amazon is the amazon section of the config, written after mail, without
	// a trailing newline.
	amazon string
	// accounts replaces the granted Accounts of the Client claude-code.
	accounts string
	toolsets string
	// approvals is the approvals section of the config, and writes the tools
	// that may write as reddit/JDoe42.
	approvals, writes string
	getenv            func(string) string
	logLevel          slog.Level
	// linkedin answers the requests to LinkedIn.
	linkedin http.RoundTripper
	// instagram answers the requests to Instagram.
	instagram http.RoundTripper
	// youtube answers the requests to YouTube.
	youtube http.RoundTripper
	// telegram connects to the fake Telegram.
	telegram []gotelegram.Option
	// twitter points at the fake X.
	twitter []gotwitter.Option
}

// startServe runs serve on a free port with the fake Reddit and one Client,
// claude-code, granted read on reddit/JDoe42.
func startServe(t *testing.T) *serveHarness {
	t.Helper()
	return startServeWith(t, serveSetup{})
}

// serveConfig writes the config file of a serve test and returns its path.
func serveConfig(t *testing.T, dir string, setup serveSetup) string {
	t.Helper()
	sum := sha256.Sum256([]byte(e2eToken))
	accounts, toolsets := setup.accounts, setup.toolsets
	if accounts == "" {
		accounts = "[reddit/JDoe42]"
	}
	if toolsets == "" {
		toolsets = "[read]"
	}
	cfg := filepath.Join(dir, "config.yaml")
	text := setup.mail + "\n" + setup.amazon + "\n" + setup.approvals + `
clients:
  - name: claude-code
    token_sha256: ` + hex.EncodeToString(sum[:]) + `
    accounts: ` + accounts + `
    toolsets: ` + toolsets + `
`
	if setup.writes != "" {
		text += "    writes:\n      reddit/JDoe42: " + setup.writes + "\n"
	}
	if err := os.WriteFile(cfg, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func startServeWith(t *testing.T, setup serveSetup) *serveHarness {
	t.Helper()
	dir := t.TempDir()
	cfg := serveConfig(t, dir, setup)
	h := &serveHarness{
		fake:   reddittest.New(t),
		socket: filepath.Join(dir, "admin.sock"),
		logs:   &syncBuffer{},
		done:   make(chan error, 1),
	}
	ready := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	h.stop = cancel
	o := serveOptions{Config: cfg, DB: filepath.Join(dir, "reach.db"), AdminSocket: h.socket, Listen: "127.0.0.1:0", LogLevel: setup.logLevel}
	go func() {
		h.done <- runServe(ctx, o, serveDeps{
			logOut:        h.logs,
			redditOpts:    h.fake.Options(),
			linkedinOpts:  []golinkedin.Option{golinkedin.WithHTTPClient(&http.Client{Transport: setup.linkedin})},
			instagramOpts: []goinstagram.Option{goinstagram.WithHTTPClient(&http.Client{Transport: setup.instagram})},
			youtubeOpts:   []goyoutube.Option{goyoutube.WithHTTPClient(&http.Client{Transport: setup.youtube})},
			telegramOpts:  setup.telegram,
			twitterOpts:   setup.twitter,
			getenv:        setup.getenv,
			ready:         func(addr string) { ready <- addr },
		})
	}()
	select {
	case addr := <-ready:
		h.url = "http://" + addr
	case err := <-h.done:
		t.Fatalf("serve stopped at start: %v\n%s", err, h.logs.String())
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not start")
	}
	t.Cleanup(func() {
		cancel()
		<-h.done
	})
	return h
}

func (h *serveHarness) importJDoe42(t *testing.T) {
	t.Helper()
	h.fake.SetCookieUser("cookie-jdoe42", "JDoe42")
	o := accountImportOptions{Platform: "reddit", Account: "JDoe42", AdminSocket: h.socket}
	if err := runAccountImport(t.Context(), o, strings.NewReader("cookie-jdoe42"), io.Discard); err != nil {
		t.Fatalf("account import: %v", err)
	}
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (h *serveHarness) connect(t *testing.T) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   h.url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{e2eToken}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestServeAnswersHealthzAndRefusesNoToken(t *testing.T) {
	h := startServe(t)
	for path, want := range map[string]int{"/healthz": http.StatusOK, "/mcp": http.StatusUnauthorized} {
		res, err := http.Post(h.url+path, "application/json", strings.NewReader(`{}`))
		if path == "/healthz" {
			res, err = http.Get(h.url + path)
		}
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s = %d, want %d", path, res.StatusCode, want)
		}
	}
}

func TestServeListsTheReadToolsWithTypedSchemas(t *testing.T) {
	h := startServe(t)
	h.importJDoe42(t)
	res, err := h.connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.InputSchema == nil || tool.OutputSchema == nil {
			t.Errorf("%s lacks a typed input or output schema", tool.Name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not declared read-only", tool.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, readTools) {
		t.Errorf("tools/list = %v, want %v", names, readTools)
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	h := startServe(t)
	h.stop()
	select {
	case err := <-h.done:
		h.done <- err // for the cleanup
		if err != nil {
			t.Errorf("serve = %v, want a clean stop", err)
		}
	case <-time.After(shutdownGrace + 5*time.Second):
		t.Fatal("serve did not stop")
	}
	if !strings.Contains(h.logs.String(), `"msg":"stopped"`) {
		t.Errorf("no stop line in the logs:\n%s", h.logs.String())
	}
}

func TestServeFeedReturnsPosts(t *testing.T) {
	h := startServe(t)
	h.importJDoe42(t)
	fixture := func(name string) reddittest.Response {
		b, err := os.ReadFile(filepath.Join("..", "..", "internal", "platform", "reddit", "testdata", "feed", name))
		if err != nil {
			t.Fatal(err)
		}
		return reddittest.Response{Body: string(b)}
	}
	h.fake.SetOperation("SubredditFeedSdui", fixture("page.json"))
	h.fake.SetOperation("PostsByIds", fixture("hydrate_page.json"))

	res, err := h.connect(t).CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "reddit_get_feed",
		Arguments: map[string]any{"source": "subreddit", "name": "golang"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("reddit_get_feed failed: %s", text)
	}
	var out struct {
		Posts []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"posts"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Posts) == 0 || out.Posts[0].ID == "" || out.Posts[0].Title == "" {
		t.Fatalf("reddit_get_feed returned no usable posts: %s", text)
	}
}

func TestServeStopsFastWithAnOpenSession(t *testing.T) {
	h := startServe(t)
	h.importJDoe42(t)
	cs := h.connect(t) // keeps its standalone SSE stream open
	if _, err := cs.ListTools(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	h.stop()
	select {
	case err := <-h.done:
		h.done <- err
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("stop with an open session took %v", took)
		}
	case <-time.After(shutdownGrace + 5*time.Second):
		t.Fatal("serve did not stop")
	}
	if strings.Contains(h.logs.String(), "grace ended") {
		t.Error("shutdown logged requests left in flight")
	}
}

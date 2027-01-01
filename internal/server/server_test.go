package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

var jDoe42 = []config.AccountRef{{Platform: "reddit", Name: "JDoe42"}}

var testClients = []config.Client{
	{Name: "claude-code", TokenSHA256: digest("cc"), Accounts: jDoe42, Toolsets: []string{"read"}},
	{Name: "watcher", TokenSHA256: digest("watcher"), Accounts: jDoe42},
	{Name: "opencode", TokenSHA256: digest("oc"), Toolsets: []string{"read"}},
}

type stubIn struct {
	Account string `json:"account,omitempty"`
}

type stubOut struct {
	Account string `json:"account"`
}

// newTestServer serves testClients with one tool, reddit_stub, and returns
// the URL and the number of times the stub reached "Reddit".
func newTestServer(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	stub := Tool{
		Tool: access.Tool{Name: "reddit_stub", Platform: "reddit", Toolset: "read"},
		Add: func(s *mcp.Server, g *access.Grant) {
			mcp.AddTool(s, &mcp.Tool{Name: "reddit_stub"},
				func(_ context.Context, _ *mcp.CallToolRequest, in stubIn) (*mcp.CallToolResult, stubOut, error) {
					account, err := g.ResolveAccount("reddit", in.Account)
					if err != nil {
						return nil, stubOut{}, err
					}
					calls.Add(1)
					return nil, stubOut{Account: account}, nil
				})
		},
	}
	h, err := NewMCPHandler(testClients, []Tool{stub}, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL, calls
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	tr := &mcp.StreamableClientTransport{
		Endpoint:             url,
		HTTPClient:           &http.Client{Transport: bearer{token, http.DefaultTransport}},
		DisableStandaloneSSE: true,
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), tr, nil)
	if err != nil {
		t.Fatalf("connect with %q: %v", token, err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestGrantedToolIsListed(t *testing.T) {
	url, _ := newTestServer(t)
	if got := toolNames(t, connect(t, url, "cc")); len(got) != 1 || got[0] != "reddit_stub" {
		t.Errorf("claude-code tools = %v, want [reddit_stub]", got)
	}
}

func TestToolsOutsideTheGrantAreHidden(t *testing.T) {
	url, _ := newTestServer(t)
	if got := toolNames(t, connect(t, url, "watcher")); len(got) != 0 {
		t.Errorf("watcher without Toolset read lists %v", got)
	}
}

func TestNoAccountOnThePlatform(t *testing.T) {
	url, _ := newTestServer(t)
	if got := toolNames(t, connect(t, url, "oc")); len(got) != 0 {
		t.Errorf("opencode without a Reddit Account lists %v", got)
	}
}

func TestCallOutsideTheGrant(t *testing.T) {
	url, calls := newTestServer(t)
	res, err := connect(t, url, "watcher").CallTool(t.Context(), &mcp.CallToolParams{Name: "reddit_stub"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "outside_grant: tool reddit_stub needs Toolset read"; !res.IsError || text(res) != want {
		t.Errorf("result = %+v %q, want error %q", res.IsError, text(res), want)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("stub ran %d times", n)
	}
}

func TestCallUsesTheDefaultAccount(t *testing.T) {
	url, calls := newTestServer(t)
	res, err := connect(t, url, "cc").CallTool(t.Context(), &mcp.CallToolParams{Name: "reddit_stub"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || res.StructuredContent.(map[string]any)["account"] != "JDoe42" {
		t.Errorf("result = %+v %q, want account JDoe42", res.StructuredContent, text(res))
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("stub ran %d times, want 1", n)
	}
}

func TestCallWithAnAccountOutsideTheGrant(t *testing.T) {
	url, calls := newTestServer(t)
	res, err := connect(t, url, "cc").CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "reddit_stub",
		Arguments: map[string]any{"account": "other"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "outside_grant: account reddit/other"; !res.IsError || text(res) != want {
		t.Errorf("result = %v %q, want error %q", res.IsError, text(res), want)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("stub ran %d times", n)
	}
}

func TestSessionIDWithAnotherClientsToken(t *testing.T) {
	url, calls := newTestServer(t)
	cs := connect(t, url, "cc")

	body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"reddit_stub","arguments":{}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer oc")
	req.Header.Set("Mcp-Session-Id", cs.ID())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("stub ran %d times", n)
	}
}

func TestSchemaRefusalGetsTheInvalidArgumentCode(t *testing.T) {
	url, calls := newTestServer(t)
	res, err := connect(t, url, "cc").CallTool(t.Context(), &mcp.CallToolParams{
		Name: "reddit_stub", Arguments: map[string]any{"account": 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !res.IsError || !strings.HasPrefix(text, "invalid_argument: ") {
		t.Fatalf("result = %q (IsError %v), want invalid_argument", text, res.IsError)
	}
	if calls.Load() != 0 {
		t.Error("the tool ran on arguments the schema refused")
	}
}

func TestUnauthenticatedRequestIsRefused(t *testing.T) {
	url, _ := newTestServer(t)
	tr := &mcp.StreamableClientTransport{Endpoint: url, DisableStandaloneSSE: true, MaxRetries: -1}
	if _, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), tr, nil); err == nil {
		t.Fatal("connect without a token succeeded")
	}
}

func TestWritesOfTheAnonymousAccountAreRefused(t *testing.T) {
	tool := Tool{Tool: access.Tool{Name: "youtube_create_post", Platform: "youtube", Toolset: "publish", Write: true, NeedsApproval: true}}
	anonymous := config.AccountRef{Platform: "youtube", Name: config.AnonymousAccount}
	_, err := NewMCPHandler([]config.Client{{
		Name: "watcher", TokenSHA256: digest("w"), Accounts: []config.AccountRef{anonymous}, Toolsets: []string{"publish"},
		Writes: map[config.AccountRef][]string{anonymous: {tool.Name}},
	}}, []Tool{tool}, nil)
	if err == nil || !strings.Contains(err.Error(), "no tool that writes as account youtube/anonymous") {
		t.Errorf("err = %v", err)
	}
}

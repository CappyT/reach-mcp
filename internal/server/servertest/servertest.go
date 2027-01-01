// Package servertest connects the adapter tests of the Write tools to a server
// that asks for each Approval.
package servertest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// Session is an MCP session whose Owner accepts every write.
type Session struct {
	// OnAsk, when not nil, runs while the Owner reads the question.
	OnAsk func()

	cs    *mcp.ClientSession
	asked []string
}

// New serves tools, with writes, to a Client that may use account.
func New(t *testing.T, account config.AccountRef, tools []server.Tool) *Session {
	t.Helper()
	s, err := server.NewLocalServer([]config.AccountRef{account}, tools, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	out := &Session{}
	out.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			out.asked = append(out.asked, r.Params.Message)
			if out.OnAsk != nil {
				out.OnAsk()
			}
			return &mcp.ElicitResult{Action: "accept"}, nil
		},
	}).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.cs.Close() })
	return out
}

// Pictures calls the Write tool name for a Client without elicitation and returns
// the pictures that the page of the Pending write shows, in order.
func Pictures(t *testing.T, account config.AccountRef, all []server.Tool, name string, args map[string]any) []string {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "pending.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	pushes := make(chan string, 1)
	ntfy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		pushes <- string(body)
	}))
	t.Cleanup(ntfy.Close)
	const token = "token"
	sum := sha256.Sum256([]byte(token))
	client := config.Client{
		Name: "test", TokenSHA256: hex.EncodeToString(sum[:]), Accounts: []config.AccountRef{account}, Toolsets: []string{"dm", "publish"},
		DefaultAccounts: map[string]string{account.Platform: account.Name}, Writes: map[config.AccountRef][]string{account: {name}},
	}
	logger := slog.New(slog.DiscardHandler)
	cfg := config.Approvals{PublicURL: "https://reach.example.test", Ntfy: config.Ntfy{URL: ntfy.URL, Topic: "reach"}}
	approvals, err := server.NewApprovals(t.Context(), db, cfg, "", []config.Client{client}, all, logger)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := server.NewMCPHandler([]config.Client{client}, all, approvals)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.NewHTTPHandler(handler, db, approvals, logger))
	t.Cleanup(srv.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	s := &Session{cs: cs}
	if text, isErr := s.call(t, name, args); isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	_, link, _ := strings.Cut(<-pushes, cfg.PublicURL)
	path := link[:strings.IndexAny(link, `"\`)]
	var out []string
	for _, m := range imgSrc.FindAllStringSubmatch(get(t, srv.URL+path), -1) {
		out = append(out, get(t, srv.URL+"/approvals/"+m[1]))
	}
	return out
}

var imgSrc = regexp.MustCompile(`<img src="([^"]*)"`)

func get(t *testing.T, url string) string {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%s = HTTP %d, %v", url, res.StatusCode, err)
	}
	return string(body)
}

// bearer sends its value as the token of the Client.
type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func (s *Session) call(t *testing.T, name string, args map[string]any) (text string, isErr bool) {
	t.Helper()
	res, err := s.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// Read calls a Read tool and decodes its result into out.
func (s *Session) Read(t *testing.T, name string, args map[string]any, out any) {
	t.Helper()
	text, isErr := s.call(t, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
}

// Write calls a Write tool, decodes its result into out and returns the text
// that the Owner approved.
func (s *Session) Write(t *testing.T, name string, args map[string]any, out any) string {
	t.Helper()
	s.asked = nil
	text, isErr := s.call(t, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
	if len(s.asked) != 1 {
		t.Fatalf("%s asked the Owner %d times, want once", name, len(s.asked))
	}
	return s.asked[0]
}

// Refused calls a tool and fails the test unless the call fails with code
// before the Owner sees it. It returns the error text.
func (s *Session) Refused(t *testing.T, name string, args map[string]any, code string) string {
	t.Helper()
	s.asked = nil
	text, isErr := s.call(t, name, args)
	if !isErr || !strings.HasPrefix(text, code+": ") {
		t.Fatalf("%s %v = %q (IsError %v), want an error with code %s", name, args, text, isErr, code)
	}
	if len(s.asked) != 0 {
		t.Fatalf("%s %v asked the Owner %q, want a refusal first", name, args, s.asked)
	}
	return text
}

// Failed calls a Write tool that the Owner accepts and fails the test unless
// the write then fails with code. It returns the error text.
func (s *Session) Failed(t *testing.T, name string, args map[string]any, code string) string {
	t.Helper()
	s.asked = nil
	text, isErr := s.call(t, name, args)
	if !isErr || !strings.HasPrefix(text, code+": ") || len(s.asked) != 1 {
		t.Fatalf("%s %v = %q (IsError %v) after %d questions, want an error with code %s after one", name, args, text, isErr, len(s.asked), code)
	}
	return text
}

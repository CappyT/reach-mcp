// Package servertest connects the adapter tests of the Write tools to a server
// that asks for each Approval.
package servertest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
)

// Session is an MCP session whose Owner accepts every write.
type Session struct {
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
			return &mcp.ElicitResult{Action: "accept"}, nil
		},
	}).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.cs.Close() })
	return out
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

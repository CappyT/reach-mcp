package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	testAccount = "agents"
	testClient  = "watcher"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// logRecords parses the JSON log lines of buf.
func logRecords(t *testing.T, buf *lockedBuffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	dec := json.NewDecoder(bytes.NewReader([]byte(buf.String())))
	for dec.More() {
		var rec map[string]any
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
	return out
}

// fixture is an adapter on a fake Stalwart.
type fixture struct {
	srv  *jmaptest.Server
	a    *Adapter
	logs *lockedBuffer
}

func testLimits() config.Limits {
	l := config.DefaultLimits
	l.RatePerMinute, l.Burst = 6000, 100
	return l
}

func testMail(srv *jmaptest.Server) config.Mail {
	return config.Mail{
		SessionURL: srv.SessionURL(),
		Accounts: []config.MailAccount{{
			Name: testAccount, Address: jmaptest.DefaultUsername, APIKeyEnv: "MAIL_API_KEY", MaskedQuota: 50,
		}},
	}
}

// newFixture starts a fake Stalwart and an adapter with debug logging. limits
// and clock may be nil.
func newFixture(t *testing.T, limits *config.Limits, clock throttle.Clock) *fixture {
	t.Helper()
	f := &fixture{srv: jmaptest.New(t), logs: &lockedBuffer{}}
	l := testLimits()
	if limits != nil {
		l = *limits
	}
	logger := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var err error
	f.a, err = NewAdapter(testMail(f.srv), l, map[string]string{testAccount: jmaptest.DefaultToken}, nil, logger, clock)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) call(op string) *call {
	return &call{a: f.a, acct: f.a.accounts[testAccount], client: testClient, op: op}
}

// fakeClock is a throttle.Clock that moves only when a test says so.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.Advance(d)
	return ctx.Err()
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// mcpFixture serves the tools of the adapter to a Client over an in-memory
// transport.
type mcpFixture struct {
	*fixture
	cs *mcp.ClientSession
}

// newMCPFixture grants the Client watcher the given Toolsets on mail/agents.
func newMCPFixture(t *testing.T, limits *config.Limits, toolsets ...string) *mcpFixture {
	t.Helper()
	f := &mcpFixture{fixture: newFixture(t, limits, nil)}
	f.connect(t, testClient, toolsets...)
	return f
}

func (f *mcpFixture) connect(t *testing.T, client string, toolsets ...string) {
	t.Helper()
	grant := access.NewGrant(config.Client{
		Name:     client,
		Toolsets: toolsets,
		Accounts: []config.AccountRef{{Platform: "mail", Name: testAccount}},
	})
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	for _, tool := range f.a.Tools() {
		if grant.AllowsTool(tool.Tool) {
			tool.Add(s, grant)
		}
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	f.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.cs.Close() })
}

// callTool runs the tool and returns its text and whether it failed.
func (f *mcpFixture) callTool(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := f.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("result has %d content blocks", len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// callOK runs the tool, fails the test on a tool error, and decodes the result.
func callOK[Out any](t *testing.T, f *mcpFixture, name string, args map[string]any) Out {
	t.Helper()
	text, failed := f.callTool(t, name, args)
	if failed {
		t.Fatalf("%s failed: %s", name, text)
	}
	var out Out
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: decode %q: %v", name, text, err)
	}
	return out
}

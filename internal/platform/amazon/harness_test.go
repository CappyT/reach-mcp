package amazon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	testAccount = "it"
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

// testdata returns the text of a file in testdata/.
func testdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// reply is one answer of the fake storefront.
type reply struct {
	Status int
	Body   string
	// Cookie, when set, is sent as a session-id cookie.
	Cookie bool
	// Err, when set, fails the request as a transport error.
	Err error
}

func okPage(body string) reply { return reply{Status: http.StatusOK, Body: body} }

func status(code int) reply { return reply{Status: code} }

// sent is one request that reached the fake storefront.
type sent struct {
	Path   string
	Query  url.Values
	Cookie string
}

// fakeAmazon is the RoundTripper behind the test http.Client. It answers by
// path, counts the requests, records the Cookie header, and can hold a
// request until a test releases it.
type fakeAmazon struct {
	mu       sync.Mutex
	routes   map[string]func(url.Values) reply
	requests []sent
	inFlight int
	peak     int
	// gate, when not nil, holds every request until it is closed.
	gate chan struct{}
}

func newFakeAmazon() *fakeAmazon {
	return &fakeAmazon{routes: map[string]func(url.Values) reply{}}
}

// handle answers path with r for every query.
func (f *fakeAmazon) handle(path string, r reply) {
	f.handleFunc(path, func(url.Values) reply { return r })
}

func (f *fakeAmazon) handleFunc(path string, fn func(url.Values) reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[path] = fn
}

func (f *fakeAmazon) sent() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sent(nil), f.requests...)
}

func (f *fakeAmazon) count() int { return len(f.sent()) }

func (f *fakeAmazon) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, sent{Path: req.URL.Path, Query: req.URL.Query(), Cookie: req.Header.Get("Cookie")})
	f.inFlight++
	f.peak = max(f.peak, f.inFlight)
	fn, gate := f.routes[req.URL.Path], f.gate
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()

	if gate != nil {
		select {
		case <-gate:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	r := reply{Status: http.StatusNotFound}
	if fn != nil {
		r = fn(req.URL.Query())
	}
	if r.Err != nil {
		return nil, r.Err
	}
	h := http.Header{"Content-Type": {"text/html; charset=utf-8"}}
	if r.Cookie {
		h.Add("Set-Cookie", "session-id=258-1234567-7654321; Path=/; Domain=.amazon.it")
	}
	return &http.Response{
		Status:        http.StatusText(r.Status),
		StatusCode:    r.Status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(strings.NewReader(r.Body)),
		ContentLength: int64(len(r.Body)),
		Request:       req,
	}, nil
}

// fixture is an adapter on a fake storefront.
type fixture struct {
	amazon *fakeAmazon
	a      *Adapter
	logs   *lockedBuffer
	clock  *fakeClock
}

func testLimits() config.Limits {
	l := config.DefaultLimits
	l.RatePerMinute, l.Burst = 6000, 100
	return l
}

func testConfig() config.Amazon {
	return config.Amazon{Accounts: []config.AmazonAccount{{Name: testAccount, Marketplace: "IT"}}}
}

// newFixture builds an adapter with debug logging, a fake clock and a fake
// storefront. limits may be nil.
func newFixture(t *testing.T, limits *config.Limits) *fixture {
	t.Helper()
	f := &fixture{amazon: newFakeAmazon(), logs: &lockedBuffer{}, clock: newFakeClock()}
	l := testLimits()
	if limits != nil {
		l = *limits
	}
	logger := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var err error
	f.a, err = NewAdapter(testConfig(), l, &http.Client{Transport: f.amazon, Timeout: 10 * time.Second}, logger, f.clock)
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

var _ throttle.Clock = (*fakeClock)(nil)

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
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

// newMCPFixture grants the Client watcher the Toolset read on amazon/it.
func newMCPFixture(t *testing.T, limits *config.Limits) *mcpFixture {
	t.Helper()
	f := &mcpFixture{fixture: newFixture(t, limits)}
	grant := access.NewGrant(config.Client{
		Name:     testClient,
		Toolsets: []string{toolsetRead},
		Accounts: []config.AccountRef{{Platform: platform, Name: testAccount}},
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
	return f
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

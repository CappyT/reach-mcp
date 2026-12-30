package instagram

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

const (
	testAccount = "brand"
	// otherAccount is granted, and stored only when a test imports it.
	otherAccount = "other"
	// ownID is the user of testdata/current_user.json.
	ownID = "9001"

	testSession = "9001%3Afakesessionvalue%3A7"
	testCSRF    = "fakecsrftokenvalue"
	testLine    = "sessionid=" + testSession + "; csrftoken=" + testCSRF + "; ds_user_id=" + ownID + "; mid=fakemidvalue"
	// newLine is a later login of the same user.
	newLine = "sessionid=9001%3Anewsessionvalue%3A7; csrftoken=newcsrftokenvalue; ds_user_id=" + ownID
)

// The requests of go-instagram that the tests answer: the REST path, or the
// name of the GraphQL document.
const (
	pMe       = "accounts/current_user/"
	pByName   = "users/example.studio/usernameinfo/"
	pByID     = "users/9001/info/"
	pPosts    = "feed/user/9001/"
	pPost     = "media/1000/info/"
	pComments = "media/1000/comments/"
	pReplies  = "media/1000/comments/8/inline_child_comments/"
	pAccounts = "fbsearch/account_serp/"
	pHashtags = "tags/search/"
	pInbox    = "news/inbox/"
	pDirect   = "direct_v2/inbox/"
	pRequests = "direct_v2/pending_inbox/"
	pThread   = "direct_v2/threads/5001/"
	pSend     = "direct_v2/threads/broadcast/text/"
	pUpload   = "rupload_igphoto/"
	pPhoto    = "media/configure/"
	pCarousel = "media/configure_sidecar/"
	pEdit     = "media/1000_9001/edit_media/"
	pDelete   = "media/1000_9001/delete/"
	pComment  = "media/1000_9001/comment/"
	pBio      = "accounts/set_biography/"
	pProfile  = "accounts/edit_profile/"
	qPost     = "PostInsightsQuery"
	qReel     = "ReelInsightsQuery"
	qOverview = "AccountInsightsOverviewQuery"
	qAudience = "AccountInsightsAudienceQuery"
)

// reply is one answer of the fake Instagram.
type reply struct {
	status int
	header http.Header
	body   string
	// before, when not nil, runs before the answer.
	before func()
	// err, when not nil, fails the request without an answer.
	err error
}

// The refusals of Instagram.
var (
	loginRequired = reply{status: 403, body: `{"message":"login_required","status":"fail"}`}
	challenge     = reply{status: 400, body: `{"message":"challenge_required","challenge":{"url":"https://example.com/challenge"},"status":"fail"}`}
	tooMany       = reply{status: 429, body: `{"message":"Please wait a few minutes before you try again.","status":"fail"}`}
	actionBlock   = reply{status: 400, body: `{"message":"feedback_required","spam":true,"status":"fail"}`}
	notFound      = reply{status: 404, body: `{"message":"fake","status":"fail"}`}
	badRequest    = reply{status: 400, body: `{"message":"Sorry, something went wrong.","status":"fail"}`}
)

// fixture answers with a file of testdata/. Each pair of edits replaces a text
// that the file holds.
func fixture(t *testing.T, name string, edits ...string) reply {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	for i := 0; i < len(edits); i += 2 {
		if !strings.Contains(body, edits[i]) {
			t.Fatalf("%s does not hold %q", name, edits[i])
		}
		body = strings.ReplaceAll(body, edits[i], edits[i+1])
	}
	return reply{status: 200, body: body}
}

// request is one request that reached the fake Instagram.
type request struct {
	op string
	// params is the query of a GET, the variables of a GraphQL document, and the
	// form of a POST with the fields of its signed_body.
	params url.Values
	cookie string
}

// fakeInstagram is the RoundTripper behind the go-instagram client. It answers
// by REST path or GraphQL document and records the requests.
type fakeInstagram struct {
	t *testing.T

	mu       sync.Mutex
	replies  map[string][]reply
	requests []request
}

// on answers op with replies in order, and repeats the last one.
func (f *fakeInstagram) on(op string, replies ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[op] = replies
}

func (f *fakeInstagram) sent() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.requests...)
}

func (f *fakeInstagram) RoundTrip(r *http.Request) (*http.Response, error) {
	req := request{op: strings.TrimPrefix(r.URL.Path, "/api/v1/"), params: r.URL.Query(), cookie: r.Header.Get("Cookie")}
	if doc := r.Header.Get("X-Fb-Friendly-Name"); doc != "" {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		req.op = doc
		if req.params, err = url.ParseQuery(string(body)); err != nil {
			return nil, err
		}
	} else if r.Method == http.MethodPost {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(req.op, "/"+pUpload) {
			req.op, req.params = pUpload, url.Values{"body": {string(body)}}
		} else if req.params, err = form(string(body)); err != nil {
			return nil, err
		}
	}
	next := f.record(req)
	if next.before != nil {
		next.before()
	}
	if next.err != nil {
		return nil, next.err
	}
	header := next.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: next.status, Header: header, Body: io.NopCloser(strings.NewReader(next.body)), Request: r}, nil
}

// form returns the fields of a POST body, and the fields of its signed_body
// among them.
func form(body string) (url.Values, error) {
	out, err := url.ParseQuery(body)
	if err != nil {
		return nil, err
	}
	if raw, ok := strings.CutPrefix(out.Get("signed_body"), "SIGNATURE."); ok {
		var signed map[string]any
		if err := json.Unmarshal([]byte(raw), &signed); err != nil {
			return nil, err
		}
		for k, v := range signed {
			if s, ok := v.(string); ok {
				out.Set(k, s)
			}
		}
	}
	return out, nil
}

func (f *fakeInstagram) record(req request) reply {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	left := f.replies[req.op]
	if len(left) == 0 {
		f.t.Errorf("unexpected request %s", req.op)
		return badRequest
	}
	if len(left) > 1 {
		f.replies[req.op] = left[1:]
	}
	return left[0]
}

// fakeClock moves only when a test or a budget wait moves it.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	slept time.Duration
	// onSleep, when not nil, runs during each wait.
	onSleep func()
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	if c.onSleep != nil {
		c.onSleep()
	}
	c.Advance(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept += d
	return nil
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type harness struct {
	fake  *fakeInstagram
	clock *fakeClock
	path  string
	logs  *bytes.Buffer
	s     *Sessions
	a     *Adapter
	cs    *mcp.ClientSession
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, config.DefaultLimits)
}

func newHarnessWith(t *testing.T, limits config.Limits) *harness {
	t.Helper()
	h := &harness{
		fake:  &fakeInstagram{t: t, replies: map[string][]reply{}},
		clock: &fakeClock{now: time.Date(2026, 12, 29, 10, 3, 0, 0, time.UTC)},
		path:  filepath.Join(t.TempDir(), "reach.db"),
		logs:  &bytes.Buffer{},
	}
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	h.s, err = NewSessions(db, limits, logger, redactor.Add, h.clock, goinstagram.WithHTTPClient(&http.Client{Transport: h.fake}))
	if err != nil {
		t.Fatal(err)
	}
	h.a = NewAdapter(h.s, limits, logger)
	h.fake.on(pMe, fixture(t, "current_user.json"))
	h.serve(t)
	return h
}

// serve connects a Client that is granted read on testAccount and otherAccount.
func (h *harness) serve(t *testing.T) {
	t.Helper()
	grant := access.NewGrant(config.Client{
		Name:            "claude-code",
		Toolsets:        []string{"read"},
		Accounts:        []config.AccountRef{{Platform: platform, Name: testAccount}, {Platform: platform, Name: otherAccount}},
		DefaultAccounts: map[string]string{platform: testAccount},
	})
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	for _, tool := range h.a.Tools() {
		tool.Add(s, grant)
	}
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	h.cs, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.cs.Close() })
}

// callTool runs the tool name and returns its text and whether it failed.
func (h *harness) callTool(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// result runs the tool name, fails the test on a tool error, and decodes the
// result into out.
func (h *harness) result(t *testing.T, name string, args map[string]any, out any) {
	t.Helper()
	text, isErr := h.callTool(t, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
}

// wantJSON fails the test unless the result of the tool name is want.
func (h *harness) wantJSON(t *testing.T, name string, args map[string]any, want string) {
	t.Helper()
	var got, wanted any
	h.result(t, name, args, &got)
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wanted) {
		text, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s = %s\nwant %s", name, text, want)
	}
}

// toolError runs the tool name and fails the test unless its error starts with
// prefix.
func (h *harness) toolError(t *testing.T, name string, args map[string]any, prefix string) {
	t.Helper()
	text, isErr := h.callTool(t, name, args)
	if !isErr || !strings.HasPrefix(text, prefix) {
		t.Errorf("%s = %q (IsError %v), want an error %q", name, text, isErr, prefix)
	}
}

// refusedUnsent fails the test unless the tool name refuses args with
// invalid_argument and sends nothing.
func (h *harness) refusedUnsent(t *testing.T, name string, args map[string]any) {
	t.Helper()
	if n := h.sentBy(func() { h.toolError(t, name, args, "invalid_argument: ") }); n != 0 {
		t.Errorf("a refused %s sent %d requests", name, n)
	}
}

// lastSent returns the parameters of the newest request.
func (h *harness) lastSent() url.Values {
	sent := h.fake.sent()
	return sent[len(sent)-1].params
}

// imported stores testAccount and gives its throttle bucket back the token.
func (h *harness) imported(t *testing.T) {
	t.Helper()
	if _, err := h.s.ImportAccount(t.Context(), testAccount, testLine); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Minute)
}

// sentBy returns how many requests fn sends.
func (h *harness) sentBy(fn func()) int {
	before := len(h.fake.sent())
	fn()
	return len(h.fake.sent()) - before
}

func (h *harness) dead(t *testing.T) bool {
	t.Helper()
	since, err := h.s.status.DeadSince(t.Context(), testAccount)
	if err != nil {
		t.Fatal(err)
	}
	return !since.IsZero()
}

// exec runs a statement on the database file through a second connection.
func (h *harness) exec(t *testing.T, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+h.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), stmt); err != nil {
		t.Fatal(err)
	}
}

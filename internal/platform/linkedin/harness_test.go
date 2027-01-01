package linkedin

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	golinkedin "github.com/CappyT/go-linkedin"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

const (
	testAccount = "main"
	testCookie  = "fake-li-at-value"
	// otherAccount is granted, and stored only when a test imports it.
	otherAccount = "other"
	// ownID is the member of testdata/me.json.
	ownID = "ACoAAFAKE000000000000000000000000000001"
)

// The query ids of go-linkedin that the tests answer.
const (
	qMe            = "voyagerIdentityDashProfiles.7186fe864099dc0343c4b65e736363e9"
	qProfile       = "voyagerIdentityDashProfiles.1adcc390339f2f37e7c8904f6f52a164"
	qLookup        = "voyagerIdentityDashProfiles.c373419325b0571f409fac35a93e7353"
	qMemberPosts   = "voyagerFeedDashProfileUpdates.5cc799b7ff273219b7fa9e21c08978a1"
	qFeed          = "voyagerFeedDashMainFeed.8a3a2fc70646e2b7462e79e23cee3935"
	qPost          = "voyagerFeedDashUpdates.5f0daf4e88c68281f1fac9d328bc386e"
	qComments      = "voyagerSocialDashComments.59bca422f480a4cc0ce56ccd81181488"
	qSearch        = "voyagerSearchDashClusters.c2c5d4b012c05a6a94396191208d45f6"
	qNotifications = "voyagerIdentityDashNotificationCards.1a1ca07d1f7a6e1033fd88d5fd2da611"
	qAnalytics     = "voyagerPremiumDashAnalyticsView.ab97af23a48cbec73287fea91750a096"
	qBreakdown     = "voyagerPremiumDashAnalyticsCard.2e915719976e3a1fa7e71749f9812c4f"
	qContent       = "voyagerPremiumDashLibraView.f007e183eb7acb47ad18eced7442c1eb"
	qInbox         = "voyagerMessagingDashMessengerConversations.7dc50d3efc3953190125aca9c05f0af6"
	qRecipients    = "voyagerMessagingDashMessengerConversations.676f7f56a71a6d38fac941d85d9fe7b1"
	qMessages      = "voyagerMessagingDashMessengerMessages.2e34c43cb6e2027955d616ce4abaf8ef"
	qOlderMessages = "voyagerMessagingDashMessengerMessages.7cde5843a127bbecc3de900d3894a74a"
	qLinkPreview   = "voyagerContentcreationDashUpdateUrlPreview.0891457da461730e024a24803ff8e1e7"
	qCreatePost    = "voyagerContentcreationDashShares.b204104430581f83625ea92a74bf7aa4"
	qEditPost      = "voyagerContentcreationDashShares.14eb3970f345c9c1128e0d57197cbf55"
	qDeletePost    = "voyagerContentcreationDashShares.3f82a2271a8c6a93dae7661d0e57ed26"
	qCreateComment = "voyagerSocialDashNormComments.cd3d2a3fd6c9b2881c7cac32847ec05e"
	qEditForm      = "voyagerIdentityDashProfileEditFormPages.36b7b4c4d54b19d1676e46838b13f994"
	qSaveForm      = "voyagerIdentityDashProfileEditFormPages.fb01e592800953eaa728cb21241a8323"
	// aSend is the action of a request without a query id.
	aSend = "createMessage"
)

// reply is one answer of the fake LinkedIn.
type reply struct {
	status int
	header http.Header
	body   string
}

// The refusals of LinkedIn.
var (
	expired     = reply{status: 302, header: http.Header{"Location": {"/voyager/api/graphql"}, "Set-Cookie": {"li_at=delete me; Max-Age=0"}}}
	challenge   = reply{status: 302, header: http.Header{"Location": {"https://www.linkedin.com/checkpoint/challenge/fake"}}}
	denied      = reply{status: 999}
	tooMany     = reply{status: 429, header: http.Header{"Retry-After": {"120"}}}
	serverError = reply{status: 503}
)

// graphQLError answers HTTP 200 without data, and with an error that has the
// status of a service behind the endpoint.
func graphQLError(status int) reply {
	return reply{status: 200, body: fmt.Sprintf(`{"data":null,"errors":[{"message":"fake message","extensions":{"status":%d}}]}`, status)}
}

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

// request is one request that reached the fake LinkedIn.
type request struct {
	queryID string
	// variables is the raw value of the query string.
	variables string
	// body is what a write sent.
	body   string
	cookie string
}

// fakeLinkedIn is the RoundTripper behind the go-linkedin client. It answers
// by queryId and records the requests.
type fakeLinkedIn struct {
	t *testing.T

	mu       sync.Mutex
	replies  map[string][]reply
	requests []request
}

// on answers queryID with replies in order, and repeats the last one.
func (f *fakeLinkedIn) on(queryID string, replies ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[queryID] = replies
}

func (f *fakeLinkedIn) sent() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]request(nil), f.requests...)
}

func (f *fakeLinkedIn) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.URL.Query()
	req := request{queryID: cmp.Or(q.Get("queryId"), q.Get("action")), cookie: r.Header.Get("Cookie")}
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		req.body = string(body)
	}
	for pair := range strings.SplitSeq(r.URL.RawQuery, "&") {
		if v, ok := strings.CutPrefix(pair, "variables="); ok {
			req.variables = v
		}
	}
	f.requests = append(f.requests, req)
	left := f.replies[req.queryID]
	if len(left) == 0 {
		f.t.Errorf("unexpected request %s", req.queryID)
		left = []reply{serverError}
	}
	if len(left) > 1 {
		f.replies[req.queryID] = left[1:]
	}
	header := left[0].header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{StatusCode: left[0].status, Header: header, Body: io.NopCloser(strings.NewReader(left[0].body)), Request: r}, nil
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
	fake  *fakeLinkedIn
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
		fake:  &fakeLinkedIn{t: t, replies: map[string][]reply{}},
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
	h.s, err = NewSessions(db, limits, logger, redactor.Add, h.clock, golinkedin.WithHTTPClient(&http.Client{Transport: h.fake}))
	if err != nil {
		t.Fatal(err)
	}
	h.a = NewAdapter(h.s, limits, logger)
	h.fake.on(qMe, fixture(t, "me.json"))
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

// lastSent returns the newest request.
func (h *harness) lastSent() request {
	sent := h.fake.sent()
	return sent[len(sent)-1]
}

// imported stores testAccount and gives its throttle bucket back the token.
func (h *harness) imported(t *testing.T) {
	t.Helper()
	if _, err := h.s.ImportAccount(t.Context(), testAccount, testCookie); err != nil {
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

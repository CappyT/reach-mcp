package twitter

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	xstore "github.com/CappyT/go-twitter/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/store"
)

// All names, ids and texts of the fixtures are invented.
const (
	testAccount = "brand"
	// otherAccount is granted, and stored only when a test imports it.
	otherAccount = "other"

	testToken = "faketokenvalue"
	testCSRF  = "fakecsrfvalue"
	testLine  = "auth_token=" + testToken + "; ct0=" + testCSRF + "; lang=en"
	newToken  = "newtokenvalue"
	// newLine is a later login of the same user.
	newLine = "auth_token=" + newToken + "; ct0=newcsrfvalue"
)

// The requests of go-twitter that the tests answer.
const (
	pMe            = "viewerQuery"
	pProfile       = "UserByScreenName"
	pPost          = "TweetResultByRestId"
	pUserPosts     = "UserTweets"
	pOriginals     = "UserOriginalsTimeline"
	pUserReplies   = "UserRepliesTimeline"
	pConversation  = "TweetDetail"
	pForYou        = "HomeTimeline"
	pFollowing     = "HomeLatestTimelineQuery"
	pBookmarks     = "BookmarkTimeline"
	pSearch        = "SearchByRawQuery"
	pNotifications = "NotificationsTimeline"
	pPostStats     = "tweetActivityQuery"
	pAccountStats  = "accountOverviewDailyQuery"
	pInbox         = "GetInitialXChatPageQuery"
	pInboxLater    = "GetInboxPageRequestQuery"
	pMessages      = "GetConversationPageQuery"
	pSend          = "/1.1/dm/new2.json"
	pCreate        = "CreateTweet"
	pCreateLong    = "createTweetNoteTweetMutation"
	pRepost        = "useRetweetMutation"
	pDelete        = "deleteTweetMutation"
	pEditProfile   = "/1.1/account/update_profile.json"

	// dataHome is the path of both home timelines.
	dataHome = "home.home_timeline_urt"
)

type (
	m     = twittertest.M
	reply = twittertest.Reply
)

var (
	ada  = twittertest.User("1", "ada", "Ada", m{"profile_bio": m{"description": "Maths"}})
	bob  = twittertest.User("2", "bob", "Bob")
	carl = twittertest.User("3", "carl", "")

	adaPost = twittertest.Post("100", ada, "Hello steam")
	bobPost = twittertest.Post("200", bob, "Hello boiler")
)

// The refusals of X.
var (
	loginRequired = twittertest.Failure(401, 32, "Could not authenticate you")
	locked        = twittertest.Failure(403, 326, "To protect our users, this account is temporarily locked")
	suspended     = twittertest.Failure(403, 64, "Your account is suspended")
	automated     = twittertest.Failure(200, 226, "This request looks like it might be automated")
	tooMany       = reply{Status: 429}
	outdated      = reply{Status: 404}
)

// fakeClock moves only when a test or a budget wait moves it.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	slept time.Duration
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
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
	fake  *twittertest.Fake
	clock *fakeClock
	path  string
	logs  *bytes.Buffer
	s     *Sessions
	a     *Adapter
	cs    *mcp.ClientSession
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := newUnconnected(t)
	h.cs = h.connect(t, toolsetRead, toolsetDM)
	return h
}

// newUnconnected is newHarness without the Client of callTool: the schemas of
// all tools take most of the time of a test.
func newUnconnected(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		fake:  twittertest.New(t),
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
	h.s, err = NewSessions(db, config.DefaultLimits, logger, redactor.Add, h.clock, h.fake.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	h.a = NewAdapter(h.s, config.DefaultLimits, logger)
	h.a.now = h.clock.Now
	h.fake.On(pMe, twittertest.Data("viewer.user_results", ada))
	return h
}

// connect returns a Client that is granted toolsets on testAccount and
// otherAccount.
func (h *harness) connect(t *testing.T, toolsets ...string) *mcp.ClientSession {
	t.Helper()
	grant := access.NewGrant(config.Client{
		Name:            "claude-code",
		Toolsets:        toolsets,
		Accounts:        []config.AccountRef{{Platform: platform, Name: testAccount}, {Platform: platform, Name: otherAccount}},
		DefaultAccounts: map[string]string{platform: testAccount},
	})
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	for _, tool := range h.a.Tools() {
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
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// writeHarness is a harness with an imported Account and a Session whose Owner
// accepts every write.
func writeHarness(t *testing.T) (*harness, *servertest.Session) {
	t.Helper()
	h := newUnconnected(t)
	h.imported(t)
	h.fake.On(pPost, post(bobPost))
	h.fake.On(pProfile, profile(bob))
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, h.a.Tools())
}

func post(p m) reply    { return twittertest.Data("tweet_result_by_rest_id", p) }
func profile(u m) reply { return twittertest.Data("user_result_by_screen_name", u) }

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

// last returns the newest request.
func (h *harness) last() twittertest.Request {
	sent := h.fake.Sent()
	return sent[len(sent)-1]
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
	before := len(h.fake.Sent())
	fn()
	return len(h.fake.Sent()) - before
}

func (h *harness) dead(t *testing.T) bool {
	t.Helper()
	since, err := h.s.status.DeadSince(t.Context(), testAccount)
	if err != nil {
		t.Fatal(err)
	}
	return !since.IsZero()
}

func (h *harness) markDead(t *testing.T) {
	t.Helper()
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
	if !h.dead(t) {
		t.Fatal("the account is not marked")
	}
}

// storedCookies returns the cookies of testAccount in the database file.
func (h *harness) storedCookies(t *testing.T) map[string]string {
	t.Helper()
	if a := h.stored(t); a != nil {
		return a.Cookies
	}
	return nil
}

// stored returns testAccount in the database file, or nil.
func (h *harness) stored(t *testing.T) *xstore.Account {
	t.Helper()
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, err := store.NewPlatformState[xstore.State](db, platform).Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st.Accounts[testAccount]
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

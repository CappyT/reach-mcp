package youtube

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	goyoutube "github.com/CappyT/go-youtube"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// All names, ids and texts of the fixtures are invented.
const (
	testAccount = "brand"
	// otherAccount is granted, and stored only when a test imports it.
	otherAccount = "other"

	ownChannel   = "UCaaaaaaaaaaaaaaaaaaaaaa"
	otherChannel = "UCbbbbbbbbbbbbbbbbbbbbbb"
	testVideo    = "vvvvvvvvvv1"
	listedVideo  = "vvvvvvvvvv2"

	testSID  = "fakesapisidvalue"
	testLine = "SAPISID=" + testSID + "; LOGIN_INFO=fakelogininfo; SID=fakesidvalue; PREF=f1"
	// newLine is a later login on the same channel.
	newLine = "SAPISID=newsapisidvalue; LOGIN_INFO=newlogininfo"
)

// The requests of go-youtube that the tests answer: the endpoint, with the page
// id or the continuation of a browse call.
const (
	pAccounts      = "account/accounts_list"
	pMe            = "account/account_menu"
	pSearch        = "search"
	pPlayer        = "player"
	pCaptionTracks = "player android"
	pCaptions      = "timedtext"
	pNext          = "next"
	pHistory       = "browse FEhistory"
	pNotifications = "browse FEnotifications_inbox"
	pAnalytics     = "yta_web/join"
	pCreate        = "comment/create_comment"
	pReply         = "comment/create_comment_reply"
	pEdit          = "comment/update_comment"
	pDelete        = "comment/perform_comment_action"
	pPost          = "backstage/create_post"
)

// reply is one answer of the fake YouTube. The zero status is 200.
type reply struct {
	status int
	header http.Header
	body   string
	// before, when not nil, runs before the answer.
	before func()
	// err, when not nil, fails the request without an answer.
	err error
}

const loggedIn = `"responseContext":{"mainAppWebResponseContext":{"datasyncId":"1001||","loggedOut":false}}`

// in answers as YouTube does for a signed-in user. The anonymous Session ignores
// the marker.
func in(body string) reply { return reply{body: "{" + loggedIn + "," + body + "}"} }

// The refusals of YouTube.
var (
	signedOut  = reply{body: `{"responseContext":{"mainAppWebResponseContext":{"loggedOut":true}}}`}
	challenge  = reply{status: 302, header: http.Header{"Location": {"https://www.youtube.com/challenge"}}}
	blocked    = reply{status: 302, header: http.Header{"Location": {"https://www.google.com/sorry/index"}}}
	tooMany    = reply{status: 429, body: `{}`}
	badRequest = reply{status: 400, body: `{"error":{"status":"INVALID_ARGUMENT"}}`}
)

// request is one request that reached the fake YouTube.
type request struct {
	op     string
	body   map[string]any
	cookie string
}

// fakeYouTube is the RoundTripper behind the go-youtube client. It answers by
// endpoint and records the requests.
type fakeYouTube struct {
	t *testing.T

	mu       sync.Mutex
	replies  map[string][]reply
	requests []request
}

// on answers op with replies in order, and repeats the last one.
func (f *fakeYouTube) on(op string, replies ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replies[op] = replies
}

func (f *fakeYouTube) sent() []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

func (f *fakeYouTube) RoundTrip(r *http.Request) (*http.Response, error) {
	req := request{op: strings.TrimPrefix(r.URL.Path, "/youtubei/v1/"), cookie: r.Header.Get("Cookie")}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req.body); err != nil {
			return nil, err
		}
	}
	switch req.op {
	case "/api/timedtext":
		req.op = pCaptions
	case "browse":
		for _, key := range []string{"browseId", "continuation"} {
			if v, ok := req.body[key].(string); ok {
				req.op += " " + v
			}
		}
	case pPlayer:
		if r.Header.Get("X-Youtube-Client-Name") == "3" {
			req.op = pCaptionTracks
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
	return &http.Response{StatusCode: max(next.status, 200), Header: header, Body: io.NopCloser(strings.NewReader(next.body)), Request: r}, nil
}

func (f *fakeYouTube) record(req request) reply {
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
	fake  *fakeYouTube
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
		fake:  &fakeYouTube{t: t, replies: map[string][]reply{}},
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
	h.s, err = NewSessions(db, limits, logger, redactor.Add, h.clock, goyoutube.WithHTTPClient(&http.Client{Transport: h.fake}))
	if err != nil {
		t.Fatal(err)
	}
	h.a = NewAdapter(h.s, limits, logger)
	h.a.now = h.clock.Now
	h.fake.on(pAccounts, channelList("Ada"))
	h.fake.on(pMe, accountMenu("Ada", ownChannel))
	h.cs = h.connect(t, config.AnonymousAccount, testAccount)
	return h
}

func channelList(title string) reply {
	return in(`"contents":[{"accountItem":{"accountName":{"simpleText":"` + title + `"},"isSelected":true}}]`)
}

func accountMenu(title, channel string) reply {
	return in(`"header":{"activeAccountHeaderRenderer":{"accountName":{"simpleText":"` + title + `"},"channelHandle":{"simpleText":"@` + strings.ToLower(title) + `"},"x":{"browseEndpoint":{"browseId":"` + channel + `"}}}}`)
}

// connect returns a Client that is granted read on accounts. Like a real one, it
// sees only the tools that its grant allows.
func (h *harness) connect(t *testing.T, accounts ...string) *mcp.ClientSession {
	t.Helper()
	c := config.Client{Name: "claude-code", Toolsets: []string{toolsetRead}}
	for _, name := range accounts {
		c.Accounts = append(c.Accounts, config.AccountRef{Platform: platform, Name: name})
	}
	grant := access.NewGrant(c)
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
	h.decode(t, name, text, out)
}

func (h *harness) decode(t *testing.T, name, text string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
}

// wantJSON fails the test unless the result of the tool name is want. It returns
// the next_page_token, which want leaves out.
func (h *harness) wantJSON(t *testing.T, name string, args map[string]any, want string) string {
	t.Helper()
	var got, wanted map[string]any
	h.result(t, name, args, &got)
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	next, _ := got["next_page_token"].(string)
	delete(got, "next_page_token")
	if !reflect.DeepEqual(got, wanted) {
		text, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s = %s\nwant %s", name, text, want)
	}
	return next
}

// toolError runs the tool name and fails the test unless its error starts with
// prefix.
func (h *harness) toolError(t *testing.T, name string, args map[string]any, prefix string) {
	t.Helper()
	text, isErr := h.callTool(t, name, args)
	if !isErr || !strings.HasPrefix(text, prefix) {
		t.Errorf("%s %v = %q (IsError %v), want an error %q", name, args, text, isErr, prefix)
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
func (h *harness) last() request {
	sent := h.fake.sent()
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

func (h *harness) markDead(t *testing.T) {
	t.Helper()
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
}

func (h *harness) storedCookies(t *testing.T) map[string]string {
	t.Helper()
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Accounts[testAccount] == nil {
		return nil
	}
	return st.Accounts[testAccount].Cookies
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

// The renderers of YouTube.
const (
	nextItem  = `{"continuationItemRenderer":{"continuationEndpoint":{"continuationCommand":{"token":"T2"}}}}`
	videoItem = `{"lockupViewModel":{"contentId":"` + listedVideo + `","contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
		"contentImage":{"x":[{"thumbnailBadgeViewModel":{"text":"18:36"}}]},
		"metadata":{"lockupMetadataViewModel":{"title":{"content":"Boilers"},"metadata":{"x":[
			{"metadataParts":[{"text":{"content":"Bob","commandRuns":[{"browseEndpoint":{"browseId":"` + otherChannel + `","canonicalBaseUrl":"/@bob"}}]}}]},
			{"metadataParts":[{"text":{"content":"2.8M views"}},{"text":{"content":"2 weeks ago"}}]}]}}}}}`
	channelItem = `{"channelRenderer":{"channelId":"` + otherChannel + `","title":{"simpleText":"Bob"},
		"videoCountText":{"simpleText":"39.7K subscribers"},"subscriberCountText":{"simpleText":"@bob"},"descriptionSnippet":{"simpleText":"Engines"}}}`
	playlistItem = `{"lockupViewModel":{"contentId":"PLtest","contentType":"LOCKUP_CONTENT_TYPE_PLAYLIST",
		"contentImage":{"x":[{"thumbnailBadgeViewModel":{"text":"22 videos"}}]},
		"metadata":{"lockupMetadataViewModel":{"title":{"content":"Engines"},"metadata":{"x":[{"metadataParts":[{"text":{"content":"Private"}}]}]}}}}}`

	videoJSON = `{"id":"` + listedVideo + `","url":"https://www.youtube.com/watch?v=` + listedVideo + `","title":"Boilers","channel_id":"` + otherChannel + `",
		"channel_name":"Bob","channel_handle":"@bob","views":"2.8M views","published":"2 weeks ago","duration":"18:36"}`
	channelJSON = `{"id":"` + otherChannel + `","url":"https://www.youtube.com/channel/` + otherChannel + `","title":"Bob","handle":"@bob",
		"subscribers":"39.7K subscribers","description":"Engines"}`
	playlistJSON = `{"id":"PLtest","url":"https://www.youtube.com/playlist?list=PLtest","title":"Engines","count":"22 videos","visibility":"Private"}`
)

// list is the first page of a list with item and a next page.
func list(item string) reply { return in(`"contents":{"x":[` + item + `,` + nextItem + `]}`) }

// player is the page of testVideo, a video of channel.
func player(channel string) reply {
	return reply{body: `{"videoDetails":{"videoId":"` + testVideo + `","title":"Steam","lengthSeconds":"213","keywords":["a"],"channelId":"` + channel + `",
		"shortDescription":"How steam works","viewCount":"1234","author":"Ada"},
		"microformat":{"playerMicroformatRenderer":{"likeCount":"12","category":"Education","publishDate":"2026-10-24T10:00:00Z"}}}`}
}

// comment is one comment as an answer splits it: a view model, and entities.
type comment struct {
	id, text string
	own      bool
}

func (c comment) view() string {
	return `{"commentKey":"k-` + c.id + `","toolbarSurfaceKey":"t-` + c.id + `"}`
}

// entities hold the toolbar with the params of every write.
func (c comment) entities() string {
	own, _ := json.Marshal(c.own)
	text, _ := json.Marshal(c.text)
	return `{"entityKey":"k-` + c.id + `","payload":{"commentEntityPayload":{"properties":{"commentId":"` + c.id + `","content":{"content":` + string(text) + `},"publishedTime":"7 days ago"},
			"author":{"channelId":"` + otherChannel + `","displayName":"@bob","isCurrentUser":` + string(own) + `},"toolbar":{"likeCountNotliked":"875","replyCount":"2"}}}},
		{"entityKey":"t-` + c.id + `","payload":{"engagementToolbarSurfaceEntityPayload":{
			"replyCommand":{"createReplyParams":"P-REPLY"},
			"menuCommand":{"x":[{"menuNavigationItemRenderer":{"updateCommentParams":"P-EDIT"}},
				{"menuNavigationItemRenderer":{"icon":{"iconType":"DELETE"},"confirmDialogRenderer":{"confirmButton":{"performCommentActionEndpoint":{"action":"A-DELETE"}}}}}]}}}}`
}

// commentSection is the first page of comments: one thread with replies, and the
// box for a new comment. The thread shows the reply shown, when there is one.
func commentSection(c comment, shown ...comment) reply {
	teaser, entities := "", c.entities()
	for _, r := range shown {
		teaser += `{"commentViewModel":` + r.view() + `},`
		entities += "," + r.entities()
	}
	return in(`"onResponseReceivedEndpoints":[{"reloadContinuationItemsCommand":{"continuationItems":[
			{"commentsHeaderRenderer":{"countText":{"simpleText":"2 Comments"},"createRenderer":{"createCommentParams":"P-CREATE"}}},
			{"commentThreadRenderer":{"commentViewModel":{"commentViewModel":` + c.view() + `},
				"replies":{"x":[` + teaser + `{"continuationItemRenderer":{"token":"R1"}}]}}},` + nextItem + `]}}],
		"frameworkUpdates":{"entityBatchUpdate":{"mutations":[` + entities + `]}}`)
}

// repliesPage is a page of replies with a next page.
func repliesPage(replies ...comment) reply {
	var views, entities []string
	for _, r := range replies {
		views = append(views, `{"commentViewModel":`+r.view()+`}`)
		entities = append(entities, r.entities())
	}
	return in(`"onResponseReceivedEndpoints":[{"appendContinuationItemsAction":{"continuationItems":[` + strings.Join(views, ",") + `,
		{"continuationItemRenderer":{"token":"R2"}}]}}],"frameworkUpdates":{"entityBatchUpdate":{"mutations":[` + strings.Join(entities, ",") + `]}}`)
}

// written is the good answer to a write that creates or changes the comment id.
func written(id string) reply {
	return in(`"actionResult":{"status":"STATUS_SUCCEEDED"},"frameworkUpdates":{"entityBatchUpdate":{"mutations":[` + comment{id: id}.entities() + `]}}`)
}

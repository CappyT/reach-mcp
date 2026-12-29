package instagram

import (
	"context"
	"net/http"
	"strings"
	"testing"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/CappyT/go-instagram/feeds"

	"github.com/CappyT/reach-mcp/internal/server"
)

const (
	opPost  = "media.ByCode"
	opFeed  = "feeds.User"
	opStats = "insights.Post"
)

// ops runs one go-instagram function of each kind that the error table names.
var ops = map[string]struct {
	path string
	run  func(ctx context.Context, sess *goinstagram.Session) error
}{
	opPost: {pPost, func(ctx context.Context, sess *goinstagram.Session) error {
		_, err := sess.Media().ByCode(ctx, "1000")
		return err
	}},
	opFeed: {pPosts, func(ctx context.Context, sess *goinstagram.Session) error {
		_, err := sess.Feeds().User(ctx, ownID, feeds.UserFeedOptions{})
		return err
	}},
	opStats: {qPost, func(ctx context.Context, sess *goinstagram.Session) error {
		_, err := sess.Insights().Post(ctx, "1000")
		return err
	}},
}

// run runs op as one tool call does, and returns the error of the tool.
func (h *harness) run(t *testing.T, op string) error {
	t.Helper()
	return h.runFunc(t, op, ops[op].run)
}

func (h *harness) runFunc(t *testing.T, op string, fn func(context.Context, *goinstagram.Session) error) error {
	t.Helper()
	c := &call{a: h.a, account: testAccount}
	return server.ToolError(t.Context(), h.a.logger, platform, testAccount, c.do(t.Context(), op, fn), h.a.mapError)
}

func wantError(t *testing.T, err error, prefix string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("err = %v, want %q", err, prefix)
	}
}

func TestErrorTable(t *testing.T) {
	const held = "rate_limited: retry after 2026-12-29T11:04:00Z"
	for name, tc := range map[string]struct {
		op     string
		answer reply
		want   string
		// next is how many requests the next call sends.
		next int
		dead bool
	}{
		"429":                  {opPost, tooMany, held, 0, false},
		"action block":         {opPost, actionBlock, held, 0, false},
		"spam flag":            {opPost, reply{status: 400, body: `{"status":"fail","message":"fake","spam":true}`}, held, 0, false},
		"login required":       {opPost, loginRequired, `needs_import: instagram account "brand" needs a new cookie import`, 0, true},
		"login on graphql":     {opStats, loginRequired, "needs_import: ", 0, true},
		"challenge":            {opPost, challenge, `needs_import: instagram asks for a verification of account "brand"`, 0, true},
		"no post":              {opPost, notFound, "not_found: ", 1, false},
		"an empty answer":      {opPost, reply{status: 200, body: `{"status":"ok","items":[]}`}, "not_found: ", 1, false},
		"no analytics":         {opStats, reply{status: 200, body: `{"data":{"ig_post_insights":null}}`}, "unavailable: instagram has no analytics", 1, false},
		"graphql error":        {opStats, reply{status: 200, body: `{"error":{"message":"fake message","code":5}}`}, "upstream: instagram: graphql: PostInsightsQuery: fake message (code 5)", 1, false},
		"HTTP 400":             {opPost, badRequest, "upstream: instagram answered HTTP 400", 1, false},
		"HTTP 503":             {opPost, reply{status: 503}, "upstream: instagram answered HTTP 503", 3, false},
		"an unreadable answer": {opPost, reply{status: 200, body: "<html>"}, "upstream: instagram call failed", 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			// go-instagram repeats a 5xx after a real pause.
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			h.fake.on(ops[tc.op].path, tc.answer)
			wantError(t, h.run(t, tc.op), tc.want)
			if h.dead(t) != tc.dead {
				t.Errorf("dead = %v, want %v", h.dead(t), tc.dead)
			}
			if got := h.sentBy(func() { h.run(t, tc.op) }); got != tc.next {
				t.Errorf("the next call sent %d requests, want %d", got, tc.next)
			}
		})
	}
}

func TestPostsOfAPrivateUser(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPosts, badRequest)
	h.fake.on(pByID, fixture(t, "profile.json", `"is_private": false`, `"is_private": true`))
	wantError(t, h.run(t, opFeed), `unavailable: the instagram user is private, and account "brand" does not follow them`)
}

func TestFailedCallLogsNoSecret(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(pPost, reply{err: http.ErrHandlerTimeout})
	err := h.run(t, opPost)
	wantError(t, err, "upstream: instagram call failed")
	logs := h.logs.String()
	if !strings.Contains(logs, "http: Handler timeout") {
		t.Errorf("the log does not name the cause:\n%s", logs)
	}
	for _, v := range []string{testSession, testCSRF, "_csrftoken", h.s.client.Identity().DeviceID} {
		if strings.Contains(logs, v) {
			t.Errorf("the logs hold %q:\n%s", v, logs)
		}
	}
}

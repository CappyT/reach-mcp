package linkedin

import (
	"context"
	"strings"
	"testing"

	"github.com/CappyT/go-linkedin/analytics"
	"github.com/CappyT/go-linkedin/feed"
	"github.com/CappyT/go-linkedin/gql"
	"github.com/CappyT/go-linkedin/model"
	"github.com/CappyT/go-linkedin/notifications"
	"github.com/CappyT/go-linkedin/profile"
	"github.com/CappyT/go-linkedin/search"
	"github.com/CappyT/go-linkedin/social"

	"github.com/CappyT/reach-mcp/internal/server"
)

const activity = "urn:li:activity:7001000000000000000"

// ops runs each go-linkedin function that the error table names.
var ops = map[string]struct {
	queryID string
	run     func(ctx context.Context, gc *gql.Client) error
}{
	opPost: {qPost, func(ctx context.Context, gc *gql.Client) error {
		_, err := feed.New(gc).Post(ctx, activity)
		return err
	}},
	opPostStats: {qAnalytics, func(ctx context.Context, gc *gql.Client) error {
		_, err := analytics.New(gc).Post(ctx, activity)
		return err
	}},
	opDemographics: {qAnalytics, func(ctx context.Context, gc *gql.Client) error {
		_, err := analytics.New(gc).Demographics(ctx, activity, analytics.MetricImpressions, analytics.Industry)
		return err
	}},
	"social.Comments": {qComments, func(ctx context.Context, gc *gql.Client) error {
		_, err := social.New(gc).Comments(ctx, "urn:li:fsd_socialDetail:fake", social.CommentOptions{})
		return err
	}},
	"profile.Profile": {qProfile, func(ctx context.Context, gc *gql.Client) error {
		_, err := profile.New(gc).Profile(ctx, "fake-member")
		return err
	}},
	"search.People": {qSearch, func(ctx context.Context, gc *gql.Client) error {
		_, err := search.New(gc).People(ctx, "fake", model.PageOptions{})
		return err
	}},
	"notifications.List": {qNotifications, func(ctx context.Context, gc *gql.Client) error {
		_, err := notifications.New(gc).List(ctx, model.PageOptions{})
		return err
	}},
}

// run runs op as one tool call does, and returns the error of the tool.
func (h *harness) run(t *testing.T, op string) error {
	t.Helper()
	return h.runFunc(t, op, ops[op].run)
}

func (h *harness) runFunc(t *testing.T, op string, fn func(context.Context, *gql.Client) error) error {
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
	for name, tc := range map[string]struct {
		op     string
		answer reply
		want   string
		// next is how many requests the next call sends.
		next int
		dead bool
	}{
		"429":                           {opPost, tooMany, "rate_limited: retry after 2026-12-29T10:06:00Z", 0, false},
		"999":                           {opPost, denied, "rate_limited: retry after 2026-12-29T11:04:00Z", 0, false},
		"session expired":               {opPost, expired, `needs_import: linkedin account "main" needs a new cookie import`, 0, true},
		"challenge":                     {opPost, challenge, `needs_import: linkedin asks for a verification of account "main"`, 0, true},
		"no post":                       {opPost, graphQLError(404), "not_found: ", 1, false},
		"no analytics":                  {opPostStats, graphQLError(403), "not_found: ", 1, false},
		"no demographics":               {opDemographics, graphQLError(403), "not_found: ", 1, false},
		"no thread":                     {"social.Comments", graphQLError(403), "not_found: ", 1, false},
		"no member":                     {"profile.Profile", graphQLError(403), "not_found: ", 1, false},
		"no search data":                {"search.People", graphQLError(403), "upstream: linkedin sent no data", 1, false},
		"no notification data":          {"notifications.List", reply{status: 200, body: `{"data":{}}`}, "upstream: linkedin sent no data", 1, false},
		"retired query id":              {opPost, reply{status: 404}, "internal: linkedin retired the query id of feed.Post", 1, false},
		"500 for a post":                {opPost, graphQLError(500), "upstream: linkedin answered status 500 for the post: it does not exist, or LinkedIn failed", 1, false},
		"500 for the analytics":         {opPostStats, graphQLError(500), "upstream: linkedin answered status 500 for the post: ", 1, false},
		"500 elsewhere":                 {"social.Comments", graphQLError(500), "upstream: linkedin: fake message (status 500)", 1, false},
		"401 of a service behind":       {opPost, graphQLError(401), "upstream: linkedin: fake message (status 401)", 1, false},
		"429 of a service behind":       {opPost, graphQLError(429), "upstream: linkedin: fake message (status 429)", 1, false},
		"HTTP 503":                      {opPost, serverError, "upstream: linkedin answered HTTP 503", 1, false},
		"analytics of another's post":   {opPostStats, reply{}, "unavailable: ", 1, false},
		"an answer that does not parse": {opPost, reply{status: 200, body: "<html>"}, "upstream: linkedin call failed", 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			if tc.answer.status == 0 {
				tc.answer = fixture(t, "unavailable.json")
			}
			h.fake.on(ops[tc.op].queryID, tc.answer)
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

func TestRetiredQueryIDIsLogged(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, reply{status: 404})
	h.run(t, opPost)
	if !strings.Contains(h.logs.String(), `"level":"ERROR","msg":"linkedin retired a query id`) {
		t.Errorf("no error line:\n%s", h.logs)
	}
}

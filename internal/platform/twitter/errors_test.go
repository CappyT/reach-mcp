package twitter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/CappyT/go-twitter/api"

	"github.com/CappyT/reach-mcp/internal/platform/twitter/twittertest"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func TestReadErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		answer reply
		want   string
	}{
		"missing":        {post(m{}), `not_found: x has nothing under this reference, or hides it from account "brand"`},
		"protected":      {post(m{"result": m{"__typename": "TweetUnavailable", "unavailable_reason": "Protected"}}), "unavailable: x does not allow this"},
		"blocked":        {twittertest.Failure(200, 136, "blocked"), "unavailable: x does not allow this"},
		"outdated":       {outdated, "internal: " + outdatedMsg},
		"unknown code":   {twittertest.Failure(400, 214, "Bad request"), `upstream: x: "Bad request" (code 214)`},
		"server error":   {reply{Status: 503, Body: "<html>"}, "upstream: x answered HTTP 503"},
		"broken answer":  {reply{Body: "<html>"}, "upstream: x call failed"},
		"network":        {reply{Err: errors.New("connection reset")}, "upstream: x call failed"},
		"no answer":      {reply{Err: context.DeadlineExceeded}, "upstream: x did not answer before the call deadline"},
		"cookie changed": {twittertest.Failure(403, 353, "csrf"), `upstream: x: "csrf" (code 353)`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.imported(t)
			h.fake.On(pPost, tc.answer)
			h.toolError(t, "x_get_post", map[string]any{"post": "200"}, tc.want)
			if h.dead(t) {
				t.Error("the error marked the account")
			}
			if want := name == "outdated"; strings.Contains(h.logs.String(), `"level":"ERROR","msg":"go-twitter needs an update"`) != want {
				t.Errorf("logs:\n%s", h.logs)
			}
		})
	}
}

// An empty answer of a list concerns no reference of the Agent.
func TestEmptyListIsNotNotFound(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.On(pForYou, reply{Body: `{"data":{}}`})
	h.toolError(t, feedTool, nil, "upstream: x sent no data")
	h.fake.On(pForYou, reply{Body: `{"data":{"home":{"home_timeline_urt":{"instructions":[]}}},"errors":[{"code":131,"message":"Internal error"}]}`})
	h.toolError(t, feedTool, nil, `upstream: x: "Internal error" (code 131)`)
}

func TestArgumentThatTheLibraryRefuses(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	token := pageToken{Tool: conversationsTool}.next("no cursor of X")
	h.toolError(t, conversationsTool, map[string]any{"page_token": token}, `invalid_argument: "no cursor of X" is not a cursor of Conversations`)
	err := &callError{op: opEditProfile, err: fmt.Errorf("%w: the edit changes nothing", api.ErrInvalidArgument)}
	if got := h.a.mapWriteError(t.Context(), testAccount, err); got == nil || got.Error() != "invalid_argument: the edit changes nothing" {
		t.Errorf("write error = %v", got)
	}
}

const mayHaveHappened = "may have happened, so check before a retry"

// A write that X did not answer may have happened, and one that X refused did
// not.
func TestWriteOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		answer     reply
		code, want string
		unknown    bool
	}{
		"network":          {reply{Err: errors.New("connection reset")}, tools.CodeUpstream, "", true},
		"deadline":         {reply{Err: context.DeadlineExceeded}, tools.CodeUpstream, "", true},
		"server error":     {reply{Status: 503, Body: "<html>"}, tools.CodeUpstream, "", true},
		"server code":      {twittertest.Failure(200, 131, "Internal error"), tools.CodeUpstream, "", true},
		"timeout code":     {twittertest.Failure(200, 29, "Timeout"), tools.CodeUpstream, "", true},
		"backend code":     {twittertest.Failure(200, 67, "Unavailable"), tools.CodeUpstream, "", true},
		"capacity code":    {twittertest.Failure(200, 130, "Over capacity"), tools.CodeUpstream, "", true},
		"no id":            {twittertest.Data("create_tweet.tweet_results", m{}), tools.CodeUpstream, "", true},
		"no result":        {reply{Body: `{}`}, tools.CodeUpstream, "", true},
		"creation code":    {twittertest.Failure(403, 189, "Error creating status"), tools.CodeUpstream, "", true},
		"no code":          {reply{Body: `{"errors":[{"message":"odd"}]}`}, tools.CodeUpstream, "", true},
		"broken answer":    {reply{Body: `<html>`}, tools.CodeUpstream, "", true},
		"duplicate":        {twittertest.Failure(200, 187, "Status is a duplicate"), tools.CodeUpstream, "repeats an earlier post", false},
		"refused reply":    {twittertest.Failure(200, 433, "The author limits the replies"), tools.CodeUpstream, `x refused: "The author limits the replies" (code 433)`, false},
		"too long":         {twittertest.Failure(403, 186, "shorter"), tools.CodeUpstream, "too long: above 280", false},
		"cookie changed":   {twittertest.Failure(403, 353, "csrf"), tools.CodeUpstream, "nothing was written: a retry is safe", false},
		"target is gone":   {twittertest.Failure(200, 385, "deleted"), tools.CodeNotFound, "nothing under this reference", false},
		"outdated":         {outdated, tools.CodeInternal, outdatedMsg, false},
		"rate limit":       {tooMany, tools.CodeRateLimited, "retry after", false},
		"refused as robot": {automated, tools.CodeRateLimited, "retry after", false},
		"expired session":  {loginRequired, tools.CodeNeedsImport, "new cookie import", false},
		"locked account":   {locked, tools.CodeNeedsImport, "https://x.com/account/access", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, s := writeHarness(t)
			h.fake.On(pCreate, tc.answer)
			text := s.Failed(t, "x_create_post", map[string]any{"text": "Hello"}, tc.code)
			if strings.Contains(text, mayHaveHappened) != tc.unknown || !strings.Contains(text, tc.want) {
				t.Errorf("error = %q", text)
			}
			sent := 0
			for _, r := range h.fake.Sent() {
				if r.Op == pCreate {
					sent++
				}
			}
			if sent != 1 {
				t.Errorf("sent the post %d times", sent)
			}
		})
	}
}

// X confirms a change with a result of its own. An answer without it proves
// nothing.
func TestChangesThatXDoesNotConfirm(t *testing.T) {
	for _, tool := range []struct {
		name, op string
		args     map[string]any
	}{
		{"x_delete_post", pDelete, map[string]any{"post": "100"}},
		{"x_repost", pRepost, map[string]any{"post": "100"}},
		{"x_update_profile", pEditProfile, map[string]any{"bio": "Engines"}},
	} {
		for name, answer := range map[string]reply{
			"empty body":   {Body: ""},
			"empty object": {Body: `{}`},
			"error text":   {Body: `{"error":"denied"}`},
			"text code":    {Body: `{"errors":[{"message":"odd","extensions":{"code":"DENIED"}}]}`},
			"server code":  twittertest.Failure(200, 131, "Internal error"),
		} {
			t.Run(tool.name+" "+name, func(t *testing.T) {
				t.Parallel()
				h, s := writeHarness(t)
				h.fake.On(pPost, post(adaPost))
				h.fake.On(pProfile, profile(ada))
				h.fake.On(tool.op, answer)
				if text := s.Failed(t, tool.name, tool.args, tools.CodeUpstream); !strings.Contains(text, mayHaveHappened) {
					t.Errorf("error = %q", text)
				}
			})
		}
	}
}

// An error before the write leaves nothing to check, also when it is a timeout.
func TestWriteThatDidNotLeave(t *testing.T) {
	for name, tc := range map[string]struct {
		op     string
		answer reply
		want   string
	}{
		"upload refused": {"INIT", twittertest.Failure(400, 324, "media type unrecognized"), `nothing was written: "media type unrecognized" (code 324)`},
		"upload lost":    {"INIT", reply{Err: context.DeadlineExceeded}, "nothing was written: a retry is safe"},
		"upload 503":     {"INIT", reply{Status: 503}, "nothing was written: HTTP 503"},
		"not signed":     {twittertest.Home, reply{Err: context.DeadlineExceeded}, "nothing was written: a retry is safe"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, s := writeHarness(t)
			h.a.fetchImage = fakePictures
			h.fake.On("INIT", reply{Body: `{"media_id_string":"77"}`})
			h.fake.On("APPEND", reply{Status: 204})
			h.fake.On("FINALIZE", reply{Body: `{"media_id_string":"77"}`})
			if tc.op == twittertest.Home {
				// A new Session has to sign again.
				if err := h.s.connect(); err != nil {
					t.Fatal(err)
				}
			}
			h.fake.On(tc.op, tc.answer)
			text := s.Failed(t, "x_create_post", map[string]any{"image_urls": []string{"https://example.com/1.jpg"}}, tools.CodeUpstream)
			if strings.Contains(text, mayHaveHappened) || !strings.Contains(text, tc.want) {
				t.Errorf("error = %q", text)
			}
			for _, r := range h.fake.Sent() {
				if r.Op == pCreate {
					t.Error("sent the post")
				}
			}
		})
	}
}

func TestLostReadBeforeAWriteIsNoUnknownOutcome(t *testing.T) {
	lost := reply{Err: errors.New("connection reset")}
	h, s := writeHarness(t)
	h.fake.On(pInbox, inboxPage(false), lost)
	h.fake.On(pProfile, profile(ada), lost)
	for tool, args := range map[string]map[string]any{
		"x_send_message":   {"conversation_id": "g9", "text": "hi"},
		"x_update_profile": {"bio": "Engines"},
	} {
		text := s.Failed(t, tool, args, tools.CodeUpstream)
		if strings.Contains(text, mayHaveHappened) || !strings.Contains(text, "nothing was written") {
			t.Errorf("%s: error = %q", tool, text)
		}
	}
}

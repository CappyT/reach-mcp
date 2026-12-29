package reddit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/model"
	"github.com/CappyT/go-reddit/users"
	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const whoamiOp = "GetRedditorIdAndUsername"

var notAuthenticated = reddittest.Response{
	Status: 401,
	Body:   `{"errors":[{"message":"no","extensions":{"code":"NOT_AUTHENTICATED"}}]}`,
}

type probeIn struct {
	Common
	Ops  int    `json:"ops,omitempty"`
	Fail string `json:"fail,omitempty"`
}

type probeOut struct {
	Names []string `json:"names"`
}

// probeTool calls Whoami Ops times (at least once), or fails as Fail names
// without calling Reddit.
func probeTool(a *Adapter) server.Tool {
	return addTool(a, "reddit_probe", "test tool", nil, func(ctx context.Context, c *call, in probeIn) (probeOut, error) {
		switch in.Fail {
		case "not_found":
			return probeOut{}, &model.NotFoundError{Kind: "subreddit", Name: "gone"}
		case "unavailable":
			return probeOut{}, &model.UnavailableError{Kind: "subreddit", Name: "private", Typename: "UnavailableSubreddit"}
		case "invalid":
			return probeOut{}, tools.Invalid("sort does not apply to saved")
		case "missing_variables":
			return probeOut{}, &gql.MissingVariablesError{Operation: "X", Missing: []string{"name"}}
		}
		out := probeOut{Names: []string{}}
		for range max(in.Ops, 1) {
			err := c.do(ctx, "Whoami", func(ctx context.Context, gc *gql.Client) error {
				_, name, err := users.Whoami(ctx, gc)
				if err == nil {
					out.Names = append(out.Names, name)
				}
				return err
			})
			if err != nil {
				return out, err
			}
		}
		return out, nil
	})
}

type adapterHarness struct {
	*harness
	a  *Adapter
	cs *mcp.ClientSession
}

// newAdapterHarness serves the probe tool and the given tools to a Client
// granted read on reddit/JDoe42. burst sets the throttle burst; max_wait is 0,
// so a call without budget fails at once. Tool tests use it as
// newAdapterHarness(t, 10, (*Adapter).feedTool) and then importJDoe42.
func newAdapterHarness(t *testing.T, burst int, extra ...func(*Adapter) server.Tool) *adapterHarness {
	t.Helper()
	h := &adapterHarness{harness: newHarness(t)}
	limits := config.DefaultLimits
	limits.RatePerMinute, limits.Burst, limits.MaxWait = 1, burst, 0
	var err error
	h.a, err = NewAdapter(h.s, limits, h.s.logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := config.Client{
		Name:     "claude-code",
		Toolsets: []string{"read"},
		Accounts: []config.AccountRef{{Platform: "reddit", Name: "JDoe42"}},
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	grant := access.NewGrant(client)
	probeTool(h.a).Add(s, grant)
	for _, mk := range extra {
		mk(h.a).Add(s, grant)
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
	return h
}

// importJDoe42 imports JDoe42 with tokens that outlive the refresh window,
// so later calls mint only when a test makes them.
func (h *adapterHarness) importJDoe42(t *testing.T) {
	t.Helper()
	h.fake.SetCookieUser("cookie-jdoe42", "JDoe42")
	if _, err := h.s.ImportAccount(t.Context(), "JDoe42", "cookie-jdoe42"); err != nil {
		t.Fatal(err)
	}
}

// callTool runs the tool name and returns its text and whether it failed.
func (h *adapterHarness) callTool(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("result has %d content blocks", len(res.Content))
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

// result runs the tool name, fails the test on a tool error, and decodes the
// structured result into out.
func (h *adapterHarness) result(t *testing.T, name string, args map[string]any, out any) {
	t.Helper()
	text, isErr := h.callTool(t, name, args)
	if isErr {
		t.Fatalf("%s failed: %s", name, text)
	}
	if err := json.Unmarshal([]byte(text), out); err != nil {
		t.Fatalf("%s result %q: %v", name, text, err)
	}
}

// toolError runs the tool name and fails the test unless it fails with code.
func (h *adapterHarness) toolError(t *testing.T, name string, args map[string]any, code string) string {
	t.Helper()
	text, isErr := h.callTool(t, name, args)
	if !isErr || !strings.HasPrefix(text, code+": ") {
		t.Fatalf("%s = %q (IsError %v), want an error with code %s", name, text, isErr, code)
	}
	return text
}

// wantUntrusted fails the test unless the result of the tool name carries the
// untrusted mark and its description ends with the note.
func (h *adapterHarness) wantUntrusted(t *testing.T, name string, args map[string]any) {
	t.Helper()
	var out struct {
		Untrusted bool `json:"untrusted"`
	}
	h.result(t, name, args, &out)
	if !out.Untrusted {
		t.Errorf("the result of %s lacks untrusted: true", name)
	}
	res, err := h.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Tools, func(tool *mcp.Tool) bool { return tool.Name == name })
	if i < 0 || !strings.HasSuffix(res.Tools[i].Description, untrustedNote) {
		t.Errorf("the description of %s does not end with the note", name)
	}
}

func (h *adapterHarness) call(t *testing.T, args map[string]any) (string, bool) {
	t.Helper()
	return h.callTool(t, "reddit_probe", args)
}

func (h *adapterHarness) wantError(t *testing.T, args map[string]any, code string) string {
	t.Helper()
	return h.toolError(t, "reddit_probe", args, code)
}

func TestTwoOperationsTakeTwoTokens(t *testing.T) {
	h := newAdapterHarness(t, 2)
	h.importJDoe42(t)

	if text, isErr := h.call(t, map[string]any{"ops": 2}); isErr {
		t.Fatalf("a two-operation call with a burst of 2 failed: %s", text)
	}
	h.wantError(t, nil, tools.CodeRateLimited)
}

func TestMint429InsideUseHoldsTheAccount(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.fake.SetTokenTTL(30 * time.Minute) // every Use mints
	h.importJDoe42(t)

	h.fake.SetMint(&reddittest.Response{Status: http.StatusTooManyRequests})
	h.wantError(t, nil, tools.CodeRateLimited)

	h.fake.SetMint(nil)
	mints := h.fake.Mints()
	h.wantError(t, nil, tools.CodeRateLimited)
	if got := h.fake.Mints() - mints; got != 0 {
		t.Errorf("a held Account sent %d mints", got)
	}
}

func TestNotAuthenticatedMintsOnceAndRetries(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)
	mints, calls := h.fake.Mints(), h.fake.Calls(whoamiOp)

	h.fake.QueueOperation(whoamiOp, notAuthenticated)
	if text, isErr := h.call(t, nil); isErr {
		t.Fatalf("call after one 401 failed: %s", text)
	}
	if got := h.fake.Mints() - mints; got != 1 {
		t.Errorf("mints = %d, want 1", got)
	}
	if got := h.fake.Calls(whoamiOp) - calls; got != 2 {
		t.Errorf("operation calls = %d, want 2 (the call and one retry)", got)
	}
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince != nil {
		t.Error("a 401 that a new mint fixed marked the Account dead")
	}
}

func TestNotAuthenticatedWithARejectedMintMarksDead(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)

	h.fake.QueueOperation(whoamiOp, notAuthenticated)
	h.fake.SetMint(&reddittest.Response{Status: 401, Body: `{"error":{"code":"INCORRECT_USERNAME_OR_PASSWORD"}}`})
	h.wantError(t, nil, tools.CodeNeedsImport)
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince == nil {
		t.Fatal("a rejected mint after a 401 left the Account alive")
	}
}

func TestNotAuthenticatedAfterAGoodMintDoesNotMark(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)

	h.fake.QueueOperation(whoamiOp, notAuthenticated)
	h.fake.QueueOperation(whoamiOp, notAuthenticated)
	h.wantError(t, nil, tools.CodeUpstream)
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince != nil {
		t.Fatal("a good mint proved the cookie alive, yet the Account was marked dead")
	}
	if text, isErr := h.call(t, nil); isErr {
		t.Fatalf("the next call failed: %s", text)
	}
}

func TestServerErrorWithNotAuthenticatedBodyDoesNotMark(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)
	mints := h.fake.Mints()

	h.fake.QueueOperation(whoamiOp, reddittest.Response{
		Status: http.StatusServiceUnavailable,
		Body:   `{"errors":[{"message":"no","extensions":{"code":"NOT_AUTHENTICATED"}}]}`,
	})
	h.wantError(t, nil, tools.CodeUpstream)
	if got := h.fake.Mints() - mints; got != 0 {
		t.Errorf("a 503 sent %d refresh mints", got)
	}
	if accounts, _ := h.s.ListAccounts(t.Context()); accounts[0].DeadSince != nil {
		t.Fatal("a 503 marked the Account dead")
	}
}

func TestDeadAccountFailsWithoutBudget(t *testing.T) {
	h := newAdapterHarness(t, 1)
	h.importJDoe42(t)
	if err := h.s.Check(t.Context(), "JDoe42", h.s.Generation("JDoe42"), gql.ErrNotAuthenticated); err == nil {
		t.Fatal("Check did not mark")
	}
	for range 3 { // a burst of 1: a call that took a token would fail with rate_limited
		text := h.wantError(t, nil, tools.CodeNeedsImport)
		if !strings.Contains(text, "JDoe42") {
			t.Errorf("%q does not name the Account", text)
		}
	}
}

func TestDeadlineDuringBudgetWaitIsRateLimited(t *testing.T) {
	err := (&Adapter{logger: slog.New(slog.DiscardHandler)}).toolError(t.Context(), "JDoe42",
		fmt.Errorf("%w: %w", throttle.ErrBudgetWait, context.DeadlineExceeded))
	if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeRateLimited {
		t.Fatalf("toolError = %v, want rate_limited", err)
	}
}

func TestEveryErrorCode(t *testing.T) {
	tests := map[string]struct {
		setup func(t *testing.T, h *adapterHarness)
		args  map[string]any
		code  string
	}{
		"outside_grant": {args: map[string]any{"account": "someone-else"}, code: tools.CodeOutsideGrant},
		"needs_import":  {code: tools.CodeNeedsImport},
		"rate_limited": {
			setup: func(t *testing.T, h *adapterHarness) { h.importJDoe42(t) },
			args:  map[string]any{"ops": 11},
			code:  tools.CodeRateLimited,
		},
		"not_found":        {args: map[string]any{"fail": "not_found"}, code: tools.CodeNotFound},
		"unavailable":      {args: map[string]any{"fail": "unavailable"}, code: tools.CodeUnavailable},
		"invalid_argument": {args: map[string]any{"fail": "invalid"}, code: tools.CodeInvalidArgument},
		"upstream": {
			setup: func(t *testing.T, h *adapterHarness) {
				h.importJDoe42(t)
				h.fake.QueueOperation(whoamiOp, reddittest.Response{
					Body: `{"errors":[{"message":"boom","extensions":{"code":"INTERNAL","echo":"cookie-jdoe42"}}]}`,
				})
			},
			code: tools.CodeUpstream,
		},
		"internal": {args: map[string]any{"fail": "missing_variables"}, code: tools.CodeInternal},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAdapterHarness(t, 10)
			if tc.setup != nil {
				tc.setup(t, h)
			}
			text := h.wantError(t, tc.args, tc.code)
			if strings.Contains(text, "cookie-jdoe42") {
				t.Errorf("error text %q holds a cookie", text)
			}
			if name == "upstream" && text != "upstream: reddit: boom" {
				t.Errorf("upstream text = %q, want the GraphQL message only", text)
			}
		})
	}
}

func TestRateLimitHeadersAreLoggedAtDebug(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)
	h.fake.SetHeader(http.Header{
		"X-Ratelimit-Used":      {"7"},
		"X-Ratelimit-Remaining": {"93"},
		"X-Ratelimit-Reset":     {"240"},
	})
	if text, isErr := h.call(t, nil); isErr {
		t.Fatal(text)
	}
	logs := h.logs.String()
	for _, want := range []string{`"msg":"reddit call"`, `"level":"DEBUG"`, `"remaining":93`, `"op":"Whoami"`, `"ok":true`} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs miss %s:\n%s", want, logs)
		}
	}
}

func TestShapeSetsTheInputSchema(t *testing.T) {
	type in struct {
		Common
		Sort string `json:"sort,omitempty"`
	}
	h := newAdapterHarness(t, 10, func(a *Adapter) server.Tool {
		return addTool(a, "reddit_shaped", "", func(tool *mcp.Tool) {
			s := schemaFor[in]()
			s.Properties["sort"].Enum = []any{"new", "top"}
			tool.InputSchema = s
		}, func(context.Context, *call, in) (probeOut, error) { return probeOut{Names: []string{}}, nil })
	})
	if text, isErr := h.callTool(t, "reddit_shaped", map[string]any{"sort": "best"}); !isErr || !strings.Contains(text, "validating") {
		t.Fatalf("a value outside the enum = %q (IsError %v), want a schema refusal", text, isErr)
	}
	h.result(t, "reddit_shaped", map[string]any{"sort": "top"}, &probeOut{})
}

func TestEveryRequestIsLoggedWithoutRateLimitHeaders(t *testing.T) {
	h := newAdapterHarness(t, 10)
	h.importJDoe42(t)
	h.fake.QueueOperation(whoamiOp, notAuthenticated)
	if text, isErr := h.call(t, map[string]any{"ops": 2}); isErr {
		t.Fatal(text)
	}
	lines := strings.Count(h.logs.String(), `"msg":"reddit call"`)
	if lines != 3 { // the first request, its retry after the 401, the second operation
		t.Errorf("reddit call lines = %d, want 3:\n%s", lines, h.logs.String())
	}
	if strings.Contains(h.logs.String(), `"remaining"`) {
		t.Error("budget fields logged without x-ratelimit headers")
	}
}

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/CappyT/reach-mcp/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeIn struct {
	Account string `json:"account,omitempty"`
	Mode    string `json:"mode,omitempty"`
}

func (f fakeIn) AccountName() string { return f.Account }

type fakeOut struct {
	Client  string `json:"client"`
	Account string `json:"account"`
}

var errMapped = errors.New("fake platform refusal")

type fakeHarness struct {
	cs     *mcp.ClientSession
	logs   *bytes.Buffer
	mapped []string
	ran    int
	tools  []Tool
}

// newFakeHarness serves two fake tools, fake_read and fake_write, to a Client
// granted fake/main and fake/other, with main as the default. Both run the
// same handler, which fails as the mode argument says.
func newFakeHarness(t *testing.T, deadline time.Duration) *fakeHarness {
	t.Helper()
	h := &fakeHarness{logs: new(bytes.Buffer)}
	logger := slog.New(slog.NewJSONHandler(h.logs, nil))
	mapErr := func(_ context.Context, account string, err error) error {
		h.mapped = append(h.mapped, account)
		if errors.Is(err, errMapped) {
			return &tools.Error{Code: tools.CodeNotFound, Msg: "mapped", Err: err}
		}
		return nil
	}
	handler := func(ctx context.Context, c Call, in fakeIn) (fakeOut, error) {
		h.ran++
		switch in.Mode {
		case "tools_error":
			return fakeOut{}, tools.Invalid("bad")
		case "rate_limited":
			return fakeOut{}, &throttle.RateLimitedError{RetryAt: time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)}
		case "outside_grant":
			return fakeOut{}, fmt.Errorf("%w: account fake/zzz", access.ErrOutsideGrant)
		case "mapped":
			return fakeOut{}, fmt.Errorf("call: %w", errMapped)
		case "mapped_deadline":
			return fakeOut{}, errors.Join(errMapped, context.DeadlineExceeded)
		case "budget":
			return fakeOut{}, fmt.Errorf("%w: %w", throttle.ErrBudgetWait, context.DeadlineExceeded)
		case "deadline":
			return fakeOut{}, fmt.Errorf("get: %w", context.DeadlineExceeded)
		case "unknown":
			return fakeOut{}, errors.New("secret-body boom")
		case "block":
			<-ctx.Done()
			return fakeOut{}, ctx.Err()
		}
		return fakeOut{Client: c.Client, Account: c.Account}, nil
	}
	h.tools = []Tool{
		AddTool(ToolSpec{Name: "fake_read", Platform: "fake", Toolset: "read", Logger: logger}, deadline, mapErr, handler),
		AddUnattendedWriteTool(ToolSpec{
			Name: "fake_write", Platform: "fake", Toolset: "write",
			Destructive: true, Idempotent: true, Logger: logger,
		}, deadline, mapErr, handler),
	}
	client := config.Client{
		Name:            "watcher",
		Toolsets:        []string{"read", "write"},
		Accounts:        []config.AccountRef{{Platform: "fake", Name: "main"}, {Platform: "fake", Name: "other"}},
		DefaultAccounts: map[string]string{"fake": "main"},
	}
	grant := access.NewGrant(client)
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	for _, tool := range h.tools {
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
	return h
}

func (h *fakeHarness) call(t *testing.T, name string, args map[string]any) (string, bool) {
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

func TestAddToolResolvesTheAccountFromTheGrant(t *testing.T) {
	h := newFakeHarness(t, time.Minute)

	text, isErr := h.call(t, "fake_read", nil)
	if isErr || text != `{"account":"main","client":"watcher"}` {
		t.Fatalf("default Account = %q (IsError %v)", text, isErr)
	}
	text, isErr = h.call(t, "fake_read", map[string]any{"account": "other"})
	if isErr || text != `{"account":"other","client":"watcher"}` {
		t.Fatalf("named Account = %q (IsError %v)", text, isErr)
	}
}

func TestAddToolRefusesAnAccountOutsideTheGrant(t *testing.T) {
	h := newFakeHarness(t, time.Minute)

	text, isErr := h.call(t, "fake_read", map[string]any{"account": "stranger"})
	if !isErr || !strings.HasPrefix(text, "outside_grant: ") || !strings.Contains(text, "fake/stranger") {
		t.Fatalf("text = %q (IsError %v), want outside_grant naming the Account", text, isErr)
	}
	if h.ran != 0 || len(h.mapped) != 0 {
		t.Errorf("handler ran %d times and mapErr %d times for a refused Account", h.ran, len(h.mapped))
	}
}

func TestAddToolEndsACallAtTheDeadline(t *testing.T) {
	h := newFakeHarness(t, 20*time.Millisecond)

	text, isErr := h.call(t, "fake_read", map[string]any{"mode": "block"})
	if !isErr || text != "upstream: fake did not answer before the call deadline" {
		t.Fatalf("text = %q (IsError %v), want the deadline error", text, isErr)
	}
}

func TestAddToolSetsReadOnlyHintFromWrite(t *testing.T) {
	h := newFakeHarness(t, time.Minute)

	if h.tools[0].Write || !h.tools[1].Write {
		t.Errorf("registry Write flags = %v and %v, want false and true", h.tools[0].Write, h.tools[1].Write)
	}
	listed, err := h.cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*mcp.ToolAnnotations{}
	for _, tool := range listed.Tools {
		byName[tool.Name] = tool.Annotations
	}
	read, write := byName["fake_read"], byName["fake_write"]
	if read == nil || write == nil {
		t.Fatalf("annotations = %v", byName)
	}
	if !read.ReadOnlyHint || read.OpenWorldHint == nil || !*read.OpenWorldHint {
		t.Errorf("read annotations = %+v, want ReadOnlyHint and OpenWorldHint", read)
	}
	if write.ReadOnlyHint || write.OpenWorldHint == nil || !*write.OpenWorldHint {
		t.Errorf("write annotations = %+v, want OpenWorldHint without ReadOnlyHint", write)
	}
	if write.DestructiveHint == nil || !*write.DestructiveHint || !write.IdempotentHint {
		t.Errorf("write annotations = %+v, want DestructiveHint and IdempotentHint", write)
	}
}

func TestToolErrorOrder(t *testing.T) {
	tests := map[string]struct {
		mode      string
		want      string
		mapCalled bool
		warns     bool
	}{
		"coded error passes through": {mode: "tools_error", want: "invalid_argument: bad"},
		"rate limit passes through":  {mode: "rate_limited", want: "rate_limited: retry after 2026-11-12T10:00:00Z"},
		"grant refusal passes":       {mode: "outside_grant", want: "outside_grant: account fake/zzz"},
		"mapper first":               {mode: "mapped", want: "not_found: mapped", mapCalled: true},
		"mapper before deadline":     {mode: "mapped_deadline", want: "not_found: mapped", mapCalled: true},
		"budget wait":                {mode: "budget", want: "rate_limited: the call deadline ended while the account waited for request budget", mapCalled: true},
		"deadline":                   {mode: "deadline", want: "upstream: fake did not answer before the call deadline", mapCalled: true},
		"unknown":                    {mode: "unknown", want: "upstream: fake call failed", mapCalled: true, warns: true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := newFakeHarness(t, time.Minute)
			text, isErr := h.call(t, "fake_write", map[string]any{"mode": tc.mode, "account": "other"})
			if !isErr || text != tc.want {
				t.Fatalf("text = %q (IsError %v), want %q", text, isErr, tc.want)
			}
			if got := len(h.mapped) > 0; got != tc.mapCalled {
				t.Errorf("mapErr called = %v, want %v", got, tc.mapCalled)
			}
			if tc.mapCalled && h.mapped[0] != "other" {
				t.Errorf("mapErr got Account %q, want other", h.mapped[0])
			}
			logs := h.logs.String()
			if got := strings.Contains(logs, `"level":"WARN"`); got != tc.warns {
				t.Errorf("warning logged = %v, want %v:\n%s", got, tc.warns, logs)
			}
			if tc.warns && (!strings.Contains(logs, `"msg":"fake call failed"`) || !strings.Contains(logs, `"account":"other"`)) {
				t.Errorf("warning line = %s", logs)
			}
			if strings.Contains(text, "secret-body") {
				t.Errorf("text %q holds the cause", text)
			}
		})
	}
}

func TestAddToolWithoutLoggerAndMapperDoesNotCrash(t *testing.T) {
	logs := new(bytes.Buffer)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	tool := AddTool(ToolSpec{Name: "bare_read", Platform: "fake", Toolset: "read"}, time.Minute, nil,
		func(_ context.Context, _ Call, in fakeIn) (fakeOut, error) {
			if in.Mode == "deadline" {
				return fakeOut{}, context.DeadlineExceeded
			}
			return fakeOut{}, errors.New("boom")
		})
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	tool.Add(s, access.NewGrant(config.Client{
		Name: "watcher", Toolsets: []string{"read"}, Accounts: []config.AccountRef{{Platform: "fake", Name: "main"}},
	}))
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

	for mode, want := range map[string]string{
		"deadline": "upstream: fake did not answer before the call deadline",
		"unknown":  "upstream: fake call failed",
	} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "bare_read", Arguments: map[string]any{"mode": mode}})
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || text != want {
			t.Errorf("%s: text = %q (IsError %v), want %q", mode, text, res.IsError, want)
		}
	}
	if !strings.Contains(logs.String(), `"msg":"fake call failed"`) {
		t.Errorf("the default logger did not get the warning:\n%s", logs.String())
	}
}

func TestToolErrorOfNilIsNil(t *testing.T) {
	if err := ToolError(t.Context(), nil, "fake", "main", nil, nil); err != nil {
		t.Fatalf("ToolError(nil) = %v", err)
	}
}

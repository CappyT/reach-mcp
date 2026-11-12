package mail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-jmap/jmap"
	"github.com/CappyT/go-jmap/jmaptest"
	"github.com/CappyT/go-jmap/stalwart"
	"github.com/CappyT/reach-mcp/internal/access"
	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/throttle"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type probeOut struct {
	Roles []string `json:"roles"`
}

// probeTool sends one Mailbox/get and names a failed method as Mailbox/get.
func probeTool(a *Adapter) server.Tool {
	spec := server.ToolSpec{Name: "mail_probe", Description: "test tool", Toolset: toolsetRead}
	return addTool(a, spec, func(ctx context.Context, c *call, in Common) (probeOut, error) {
		roles, err := mailboxes(ctx, c)
		return probeOut{Roles: roles}, inMethod("Mailbox/get", err)
	})
}

func newProbeFixture(t *testing.T, limits *config.Limits, clock throttle.Clock) *mcpFixture {
	t.Helper()
	f := &mcpFixture{fixture: newFixture(t, limits, clock)}
	grant := access.NewGrant(config.Client{
		Name:     testClient,
		Toolsets: []string{"read"},
		Accounts: []config.AccountRef{{Platform: "mail", Name: testAccount}},
	})
	s := mcp.NewServer(&mcp.Implementation{Name: "reach-mcp"}, nil)
	probeTool(f.a).Add(s, grant)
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

func (f *mcpFixture) wantFailure(t *testing.T, want string) {
	t.Helper()
	text, failed := f.callTool(t, "mail_probe", nil)
	if !failed || text != want {
		t.Fatalf("got failed=%v %q, want %q", failed, text, want)
	}
}

func (f *mcpFixture) wantOK(t *testing.T) {
	t.Helper()
	if text, failed := f.callTool(t, "mail_probe", nil); failed {
		t.Fatalf("failed: %s", text)
	}
}

func rejectedRecords(t *testing.T, f *fixture) int {
	t.Helper()
	n := 0
	for _, rec := range logRecords(t, f.logs) {
		if rec["level"] == "ERROR" {
			n++
			if rec["msg"] != "mail api key rejected" || rec["account"] != "agents" {
				t.Errorf("error line = %v", rec)
			}
		}
	}
	return n
}

func TestRejectedKeyMarksTheAccountAndStopsTraffic(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.wantOK(t)
	f.srv.SetToken("rotated-in-stalwart")
	want := `needs_import: mail account "agents" needs a new API key`
	f.wantFailure(t, want)
	if f.a.accounts[testAccount].rejected.Load() == nil {
		t.Fatal("the Account is not marked")
	}
	// The server accepts the key again, so any request would now succeed.
	f.srv.SetToken(jmaptest.DefaultToken)
	sessions, api := f.srv.SessionRequests(), f.srv.APIRequests()
	f.wantFailure(t, want)
	f.wantFailure(t, want)
	if f.srv.SessionRequests() != sessions || f.srv.APIRequests() != api {
		t.Fatal("a marked Account sent a request")
	}
	if n := rejectedRecords(t, f.fixture); n != 1 {
		t.Fatalf("%d error log lines, want 1", n)
	}
}

func TestRejectedKeyOnTheApiRequestMarksTheAccount(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.wantOK(t)
	f.srv.FailNext(401, "")
	f.wantFailure(t, `needs_import: mail account "agents" needs a new API key`)
	if f.a.accounts[testAccount].rejected.Load() == nil {
		t.Fatal("the Account is not marked")
	}
}

func TestServerErrorsAndTimeoutsDoNotMarkTheAccount(t *testing.T) {
	limits := testLimits()
	limits.CallDeadline = 200 * time.Millisecond
	f := newProbeFixture(t, &limits, nil)
	f.srv.FailNext(503, "")
	f.wantFailure(t, "upstream: stalwart answered HTTP 503")
	f.wantOK(t)

	release := f.srv.Block()
	f.wantFailure(t, "upstream: mail did not answer before the call deadline")
	release()
	f.wantOK(t)
	if f.a.accounts[testAccount].rejected.Load() != nil {
		t.Fatal("the Account is marked")
	}
	if n := rejectedRecords(t, f.fixture); n != 0 {
		t.Fatalf("%d error log lines", n)
	}
}

func TestRateLimitHoldsTheAccount(t *testing.T) {
	clock := newFakeClock()
	f := newProbeFixture(t, nil, clock)
	start := clock.Now()
	f.srv.FailNext(429, "5")
	f.wantFailure(t, "rate_limited: retry after "+start.Add(5*time.Second).Format(time.RFC3339))
	f.wantFailure(t, "rate_limited: retry after "+start.Add(5*time.Second).Format(time.RFC3339))
	clock.Advance(5 * time.Second)
	f.wantOK(t)

	now := clock.Now()
	f.srv.FailNext(429, "")
	f.wantFailure(t, "rate_limited: retry after "+now.Add(60*time.Second).Format(time.RFC3339))
	clock.Advance(60 * time.Second)
	f.wantOK(t)
	if f.a.accounts[testAccount].rejected.Load() != nil {
		t.Fatal("the Account is marked")
	}
}

func TestConcurrentRequestLimitHasNoHold(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.srv.LimitNext("maxConcurrentRequests")
	f.wantFailure(t, "rate_limited: stalwart refused a concurrent request, retry")
	f.wantOK(t)
}

func TestOtherLimitsAreInternal(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.srv.LimitNext("maxSizeRequest")
	text, failed := f.callTool(t, "mail_probe", nil)
	if !failed || !strings.HasPrefix(text, "internal: ") {
		t.Fatalf("got %q", text)
	}
}

func TestMethodErrors(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.srv.MethodErrorNext("Mailbox/get", "forbidden", "no")
	f.wantFailure(t, "internal: the API key lacks a permission for Mailbox/get")
	f.srv.MethodErrorNext("Mailbox/get", "anchorNotFound", "")
	f.wantFailure(t, "invalid_argument: page token expired, start the search again")
	f.srv.MethodErrorNext("Mailbox/get", "serverFail", "disk gone")
	f.wantFailure(t, "upstream: serverFail: disk gone")
	f.srv.MethodErrorNext("Mailbox/get", "serverFail", "")
	f.wantFailure(t, "upstream: serverFail")
	f.wantOK(t)
}

func TestMapErrorTable(t *testing.T) {
	f := newFixture(t, nil, nil)
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"unauthorized", jmap.ErrUnauthorized, `needs_import: mail account "agents" needs a new API key`},
		{"concurrent", &jmap.LimitError{Limit: "maxConcurrentRequests"}, "rate_limited: stalwart refused a concurrent request, retry"},
		{"other limit", &jmap.LimitError{Limit: "maxCallsInRequest"}, "internal: "},
		{"foreign api url", jmap.ErrForeignAPIURL, "internal: "},
		{"too large", jmap.ErrTooLarge, "internal: "},
		{"http", &jmap.HTTPError{Status: 502}, "upstream: stalwart answered HTTP 502"},
		{"forbidden", inMethod("Email/query", &jmap.MethodError{Type: "forbidden"}), "internal: the API key lacks a permission for Email/query"},
		{"over quota", stalwart.ErrOverQuota, "upstream: masked address quota reached; disabled addresses still count. The Owner removes old ones in the Stalwart WebUI."},
		{"bad prefix", &stalwart.SetError{Type: "invalidProperties", Properties: []string{"emailPrefix"}}, "invalid_argument: prefix must be 1 to 64 letters, digits or underscores, not starting with an underscore"},
		{"other set error", &stalwart.SetError{Type: "invalidProperties", Properties: []string{"forDomain"}, Description: "bad"}, "upstream: invalidProperties: bad"},
		{"not found set error", &stalwart.SetError{Type: "notFound"}, "upstream: notFound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := f.a.mapError(t.Context(), "agents", tc.err)
			if got == nil || !strings.HasPrefix(got.Error(), tc.want) {
				t.Fatalf("got %v, want prefix %q", got, tc.want)
			}
			if !errors.Is(got, tc.err) {
				t.Fatal("the mapped error lost its cause")
			}
		})
	}
	if got := f.a.mapError(t.Context(), "agents", errors.New("other")); got != nil {
		t.Fatalf("an unknown error mapped to %v", got)
	}
}

func TestNoErrorTextHoldsTheKeyOrABody(t *testing.T) {
	f := newProbeFixture(t, nil, nil)
	f.srv.AddMessage(jmaptest.Message{Subject: "secret subject", Text: "secret body"})
	f.srv.FailNext(500, "")
	text, _ := f.callTool(t, "mail_probe", nil)
	if strings.Contains(text, jmaptest.DefaultToken) || strings.Contains(text, "secret") {
		t.Fatalf("text = %q", text)
	}
}

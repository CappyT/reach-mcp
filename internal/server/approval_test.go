package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type postIn struct {
	Account string `json:"account,omitempty"`
	Text    string `json:"text"`
}

func (p postIn) AccountName() string { return p.Account }

type postOut struct {
	URL string `json:"url"`
}

// gateHarness serves reddit_post, a tool that needs an Approval, to two
// Clients. writer may use it as reddit/main only, reader not at all.
type gateHarness struct {
	url     string
	db      *store.DB
	app     *Approvals
	mu      sync.Mutex
	posted  []string
	pushes  []map[string]any
	pushErr int
	now     time.Time
}

func newGateHarness(t *testing.T, withPush bool) *gateHarness {
	t.Helper()
	h := &gateHarness{now: time.Now()}
	post := AddWriteTool(ToolSpec{Name: "reddit_post", Platform: "reddit", Toolset: "publish"}, time.Minute, nil,
		func(_ context.Context, _ Call, in postIn) (string, error) {
			if in.Text == "" {
				return "", tools.Invalid("text is empty")
			}
			return "post " + in.Text, nil
		},
		func(_ context.Context, c Call, in postIn) (postOut, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.posted = append(h.posted, c.Account+":"+in.Text)
			if in.Text == "slow" {
				return postOut{}, context.DeadlineExceeded
			}
			return postOut{URL: "https://example.test/1"}, nil
		})
	h.serve(t, withPush, post)
	return h
}

// serve starts the server with tool as the only one.
func (h *gateHarness) serve(t *testing.T, withPush bool, tool Tool) {
	t.Helper()
	accounts := []config.AccountRef{{Platform: "reddit", Name: "main"}, {Platform: "reddit", Name: "alt"}}
	defaults := map[string]string{"reddit": "main"}
	clients := []config.Client{
		{
			Name: "writer", TokenSHA256: digest("w"), Accounts: accounts, DefaultAccounts: defaults, Toolsets: []string{"publish"},
			Writes: map[config.AccountRef][]string{accounts[0]: {tool.Name}},
		},
		{Name: "reader", TokenSHA256: digest("r"), Accounts: accounts, DefaultAccounts: defaults, Toolsets: []string{"publish"}},
	}
	var err error
	if h.db, err = store.Open(t.Context(), filepath.Join(t.TempDir(), "reach.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.db.Close() })
	logger := slog.New(slog.DiscardHandler)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.url = srv.URL
	if withPush {
		ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.pushErr != 0 {
				w.WriteHeader(h.pushErr)
				return
			}
			var push map[string]any
			if err := json.NewDecoder(r.Body).Decode(&push); err != nil {
				t.Error(err)
			}
			push["auth"] = r.Header.Get("Authorization")
			h.pushes = append(h.pushes, push)
		}))
		t.Cleanup(ntfy.Close)
		cfg := config.Approvals{PublicURL: srv.URL + "/", Ntfy: config.Ntfy{URL: ntfy.URL, Topic: "reach"}}
		if h.app, err = NewApprovals(t.Context(), h.db, cfg, "tk", clients, []Tool{tool}, logger); err != nil {
			t.Fatal(err)
		}
		h.app.now = func() time.Time { return h.now }
	}
	mcpHandler, err := NewMCPHandler(clients, []Tool{tool}, h.app)
	if err != nil {
		t.Fatal(err)
	}
	mux.Handle("/", NewHTTPHandler(mcpHandler, h.db, h.app, logger))
}

// connect opens a session of token. A nil answer makes a Client without
// elicitation.
func (h *gateHarness) connect(t *testing.T, token string, answer func(message string) string) *mcp.ClientSession {
	t.Helper()
	var opts mcp.ClientOptions
	if answer != nil {
		opts.ElicitationHandler = func(_ context.Context, r *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: answer(r.Params.Message)}, nil
		}
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &opts).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             h.url + "/mcp",
		HTTPClient:           &http.Client{Transport: bearer{token, http.DefaultTransport}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return text(res), res.IsError
}

func (h *gateHarness) did(t *testing.T, want ...string) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Equal(h.posted, want) {
		t.Errorf("posted %q, want %q", h.posted, want)
	}
}

// link returns the URL of a button of push i.
func (h *gateHarness) link(t *testing.T, i int, label string) string {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if i >= len(h.pushes) {
		t.Fatalf("%d pushes, want more than %d", len(h.pushes), i)
	}
	for _, a := range h.pushes[i]["actions"].([]any) {
		if a := a.(map[string]any); a["label"] == label {
			return a["url"].(string)
		}
	}
	return ""
}

func (h *gateHarness) submit(t *testing.T, cs *mcp.ClientSession, body string) pendingOut {
	t.Helper()
	got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": body})
	var out pendingOut
	if err := json.Unmarshal([]byte(got), &out); failed || err != nil || out.Status != store.WritePending {
		t.Fatalf("submit = %q (failed %v), want a pending write", got, failed)
	}
	return out
}

func (h *gateHarness) status(t *testing.T, cs *mcp.ClientSession, id string) pendingOut {
	t.Helper()
	got, failed := callTool(t, cs, statusTool, map[string]any{"id": id})
	var out pendingOut
	if err := json.Unmarshal([]byte(got), &out); failed || err != nil {
		t.Fatalf("status = %q (failed %v)", got, failed)
	}
	return out
}

func request(t *testing.T, method, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestWriteRunsOnlyWhenTheOwnerAccepts(t *testing.T) {
	for action, want := range map[string]string{
		"accept":  `{"url":"https://example.test/1"}`,
		"decline": "not_approved: the Owner rejected",
		"cancel":  "not_approved: the Owner closed",
	} {
		t.Run(action, func(t *testing.T) {
			h := newGateHarness(t, true)
			var asked []string
			cs := h.connect(t, "w", func(m string) string { asked = append(asked, m); return action })
			got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": "hello"})
			if !strings.HasPrefix(got, want) || failed != (action != "accept") {
				t.Errorf("result = %q (failed %v), want %q", got, failed, want)
			}
			if !slices.Equal(asked, []string{"reddit/main: post hello"}) {
				t.Errorf("asked %q", asked)
			}
			if action == "accept" {
				h.did(t, "main:hello")
			} else {
				h.did(t)
			}
			if len(h.pushes) != 0 {
				t.Error("a Client with elicitation also caused a push")
			}
		})
	}
}

func TestBadArgumentsNeverReachTheOwner(t *testing.T) {
	h := newGateHarness(t, true)
	cs := h.connect(t, "w", func(string) string { t.Error("the Owner was asked"); return "accept" })
	for want, args := range map[string]map[string]any{
		"invalid_argument: ":                      {"text": 5},
		"invalid_argument: text is empty":         {"text": ""},
		"outside_grant: the config does not":      {"text": "x", "account": "alt"},
		"outside_grant: account reddit/stranger":  {"text": "x", "account": "stranger"},
		"invalid_argument: validating root: unex": {"text": "x", "txet": "y"},
	} {
		if got, failed := callTool(t, cs, "reddit_post", args); !failed || !strings.HasPrefix(got, want) {
			t.Errorf("%v = %q (failed %v), want %q", args, got, failed, want)
		}
	}
	h.did(t)
}

func TestClientWithoutWritesDoesNotSeeTheTool(t *testing.T) {
	h := newGateHarness(t, true)
	if got := toolNames(t, h.connect(t, "r", nil)); len(got) != 0 {
		t.Errorf("reader lists %v", got)
	}
	if got := toolNames(t, h.connect(t, "w", nil)); !slices.Equal(got, []string{statusTool, "reddit_post"}) {
		t.Errorf("writer lists %v", got)
	}
}

func TestWriteWithoutAnyWayToAskIsRefused(t *testing.T) {
	h := newGateHarness(t, false)
	if got, failed := callTool(t, h.connect(t, "w", nil), "reddit_post", map[string]any{"text": "x"}); !failed || !strings.HasPrefix(got, "not_approved: ") {
		t.Errorf("result = %q (failed %v)", got, failed)
	}
	h.did(t)
}

func TestPendingWriteRunsOnceAfterTheApproval(t *testing.T) {
	h := newGateHarness(t, true)
	cs := h.connect(t, "w", nil)
	out := h.submit(t, cs, "hello")
	if again := h.submit(t, cs, "hello"); again.ID != out.ID || len(h.pushes) != 1 {
		t.Errorf("a repeated call made write %s next to %s and %d pushes", again.ID, out.ID, len(h.pushes))
	}
	if p := h.pushes[0]; p["topic"] != "reach" || p["message"] != "reddit/main: post hello" || p["auth"] != "Bearer tk" {
		t.Errorf("push = %v", p)
	}
	page := h.link(t, 0, "Open")
	if strings.Contains(string(mustJSON(t, out)), strings.TrimPrefix(page, h.url+"/approvals/")) {
		t.Error("the Client got the approval token")
	}
	if code, body := request(t, http.MethodGet, page); code != http.StatusOK || !strings.Contains(body, "post hello") {
		t.Errorf("page = %d %s", code, body)
	}
	h.did(t)

	approve := h.link(t, 0, "Approve")
	if code, _ := request(t, http.MethodPost, approve); code != http.StatusOK {
		t.Errorf("approve = %d", code)
	}
	if code, _ := request(t, http.MethodPost, approve); code != http.StatusConflict {
		t.Errorf("second approve = %d, want 409", code)
	}
	h.did(t, "main:hello")
	if got := h.status(t, cs, out.ID); got.Status != store.WriteDone || string(got.Result) != `{"url":"https://example.test/1"}` {
		t.Errorf("status = %+v", got)
	}
	if w, err := h.db.PendingWriteOf(t.Context(), "writer", out.ID, h.now); err != nil || w.Args != "" || w.Summary != "" {
		t.Errorf("a done write keeps its content: %+v, %v", w, err)
	}
	if got, failed := callTool(t, h.connect(t, "w", nil), statusTool, map[string]any{"id": "nope"}); !failed || !strings.HasPrefix(got, "not_found: ") {
		t.Errorf("unknown id = %q", got)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPendingWriteThatDoesNotRun(t *testing.T) {
	h := newGateHarness(t, true)
	cs := h.connect(t, "w", nil)

	rejected := h.submit(t, cs, "a")
	if code, _ := request(t, http.MethodPost, h.link(t, 0, "Reject")); code != http.StatusOK {
		t.Errorf("reject = %d", code)
	}
	if got := h.status(t, cs, rejected.ID); got.Status != store.WriteRejected {
		t.Errorf("status = %+v, want rejected", got)
	}

	expired := h.submit(t, cs, "b")
	h.now = h.now.Add(pendingLife)
	if code, _ := request(t, http.MethodPost, h.link(t, 1, "Approve")); code != http.StatusConflict {
		t.Errorf("approve after the expiry = %d, want 409", code)
	}
	if got := h.status(t, cs, expired.ID); got.Status != store.WriteExpired {
		t.Errorf("status = %+v, want expired", got)
	}
	if code, _ := request(t, http.MethodPost, h.url+"/approvals/WRONG/approve"); code != http.StatusNotFound {
		t.Errorf("unknown token = %d, want 404", code)
	}
	h.did(t)
}

func TestFailedPendingWriteTellsThatItMayHaveHappened(t *testing.T) {
	h := newGateHarness(t, true)
	cs := h.connect(t, "w", nil)
	out := h.submit(t, cs, "slow")
	if code, _ := request(t, http.MethodPost, h.link(t, 0, "Approve")); code != http.StatusBadGateway {
		t.Errorf("approve = %d, want 502", code)
	}
	if got := h.status(t, cs, out.ID); got.Status != store.WriteFailed || !strings.Contains(got.Error, "may have happened") {
		t.Errorf("status = %+v", got)
	}
}

func TestLongWriteHasNoApproveButton(t *testing.T) {
	h := newGateHarness(t, true)
	h.submit(t, h.connect(t, "w", nil), strings.Repeat("è", pushText))
	if h.link(t, 0, "Approve") != "" || h.link(t, 0, "Open") == "" || h.link(t, 0, "Reject") == "" {
		t.Errorf("actions = %v", h.pushes[0]["actions"])
	}
	if n := len(h.pushes[0]["message"].(string)); n > 4096 {
		t.Errorf("the push message has %d bytes", n)
	}
}

func TestFailedPushLeavesNoPendingWrite(t *testing.T) {
	h := newGateHarness(t, true)
	h.pushErr = http.StatusForbidden
	cs := h.connect(t, "w", nil)
	if got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": "x"}); !failed || !strings.HasPrefix(got, "upstream: ") {
		t.Errorf("result = %q (failed %v)", got, failed)
	}
	h.pushErr = 0
	h.submit(t, cs, "x")
	if len(h.pushes) != 1 {
		t.Errorf("%d pushes after the retry, want 1", len(h.pushes))
	}
}

func TestWritesEntryThatCannotWorkIsRefused(t *testing.T) {
	post := AddWriteTool(ToolSpec{Name: "reddit_post", Platform: "reddit", Toolset: "publish"}, time.Minute, nil,
		func(context.Context, Call, postIn) (string, error) { return "", nil },
		func(context.Context, Call, postIn) (postOut, error) { return postOut{}, nil })
	main := config.AccountRef{Platform: "reddit", Name: "main"}
	for name, c := range map[string]config.Client{
		"unknown tool":    {Toolsets: []string{"publish"}, Writes: map[config.AccountRef][]string{main: {"reddit_pots"}}},
		"other platform":  {Toolsets: []string{"publish"}, Writes: map[config.AccountRef][]string{{Platform: "linkedin", Name: "x"}: {"reddit_post"}}},
		"missing toolset": {Toolsets: []string{"read"}, Writes: map[config.AccountRef][]string{main: {"reddit_post"}}},
	} {
		c.Name, c.TokenSHA256 = "c", digest("c")
		if _, err := NewMCPHandler([]config.Client{c}, []Tool{post}, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

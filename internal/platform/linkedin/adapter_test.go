package linkedin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CappyT/go-linkedin/gql"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func TestUnknownAccountSendsNothing(t *testing.T) {
	h := newHarness(t)
	wantError(t, h.run(t, opPost), `needs_import: linkedin account "main" is not imported`)
	if n := len(h.fake.sent()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

func TestDeadAccountTakesNoToken(t *testing.T) {
	limits := config.DefaultLimits
	limits.Burst, limits.MaxWait = 1, 0
	h := newHarnessWith(t, limits)
	h.imported(t)
	h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
	for range 3 { // a call that took a token would fail with rate_limited
		wantError(t, h.run(t, opPost), "needs_import: ")
	}
}

func TestNoTokenWithinMaxWaitSendsNothing(t *testing.T) {
	limits := config.DefaultLimits
	limits.Burst, limits.MaxWait = 1, 0
	h := newHarnessWith(t, limits)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	if err := h.run(t, opPost); err != nil {
		t.Fatal(err)
	}
	var err error
	if n := h.sentBy(func() { err = h.run(t, opPost) }); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	wantError(t, err, "rate_limited: ")
}

func TestCallThatWaitsDuringTheRefusalSendsNothing(t *testing.T) {
	limits := config.DefaultLimits
	limits.Burst = 1
	h := newHarnessWith(t, limits)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"))
	if err := h.run(t, opPost); err != nil {
		t.Fatal(err)
	}
	h.clock.onSleep = func() {
		h.s.status.Reject(t.Context(), testAccount, h.s.status.Generation(testAccount), reasonExpired)
	}
	var err error
	if n := h.sentBy(func() { err = h.run(t, opPost) }); n != 0 {
		t.Errorf("sent %d requests", n)
	}
	wantError(t, err, "needs_import: ")
	if h.clock.slept == 0 {
		t.Error("the call did not wait")
	}
}

func TestRefusalAfterANewerImportMarksNothing(t *testing.T) {
	for name, refusal := range map[string]reply{"expired": expired, "challenge": challenge} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(qPost, refusal, fixture(t, "post.json"))
			err := h.runFunc(t, opPost, func(ctx context.Context, gc *gql.Client) error {
				if _, err := h.s.ImportAccount(ctx, testAccount, "new-cookie"); err != nil {
					t.Fatal(err)
				}
				return ops[opPost].run(ctx, gc)
			})
			wantError(t, err, "upstream: linkedin session replaced during the call; retry")
			if h.dead(t) {
				t.Error("the refusal of the old session marked the new one")
			}
			if err := h.run(t, opPost); err != nil {
				t.Errorf("the next call: %v", err)
			}
		})
	}
}

func TestCallsAreLoggedAtDebug(t *testing.T) {
	h := newHarness(t)
	h.imported(t)
	h.fake.on(qPost, fixture(t, "post.json"), reply{status: http.StatusBadRequest})
	h.run(t, opPost)
	h.run(t, opPost)
	var got []map[string]any
	for line := range strings.Lines(h.logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		if rec["msg"] == "linkedin call" {
			got = append(got, rec)
		}
	}
	if len(got) != 2 {
		t.Fatalf("lines = %v, want 2", got)
	}
	for i, want := range []map[string]any{{"ok": true, "status": 0.0}, {"ok": false, "status": 400.0}} {
		if got[i]["level"] != "DEBUG" || got[i]["account"] != testAccount || got[i]["op"] != opPost ||
			got[i]["ok"] != want["ok"] || got[i]["status"] != want["status"] || got[i]["rate_limited"] != false {
			t.Errorf("line %d = %v, want %v", i, got[i], want)
		}
	}
}

func TestPageTokenBindsTheToolAndTheQuery(t *testing.T) {
	first, err := readPageToken("", "linkedin_search", "people", "go")
	if err != nil {
		t.Fatal(err)
	}
	first.Start, first.Token = 10, "token-1"
	text := tools.EncodePageToken(first)
	got, err := readPageToken(text, "linkedin_search", "people", "go")
	if o := got.options(); err != nil || o.Start != 10 || o.Token != "token-1" || o.Count != pageSize {
		t.Errorf("options = %+v, %v", o, err)
	}
	if first.next(nil) != "" {
		t.Error("the last page has a token")
	}
	for name, args := range map[string][]string{
		"another tool":  {"linkedin_get_feed"},
		"another query": {"linkedin_search", "people", "rust"},
		"another type":  {"linkedin_search", "companies", "go"},
	} {
		_, err := readPageToken(text, args[0], args[1:]...)
		t.Run(name, func(t *testing.T) { wantError(t, err, "invalid_argument: ") })
	}
}

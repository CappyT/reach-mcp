package instagram

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	goinstagram "github.com/CappyT/go-instagram"

	"github.com/CappyT/reach-mcp/internal/config"
)

func TestUnknownAccountSendsNothing(t *testing.T) {
	h := newHarness(t)
	wantError(t, h.run(t, opPost), `needs_import: instagram account "brand" is not imported`)
	if n := len(h.fake.sent()); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

func TestDeadAccountTakesNoToken(t *testing.T) {
	limits := config.DefaultLimits
	limits.Burst, limits.MaxWait = 1, 0
	h := newHarnessWith(t, limits)
	h.imported(t)
	h.markDead(t)
	for range 3 { // a call that took a token would fail with rate_limited
		wantError(t, h.run(t, opPost), "needs_import: ")
	}
}

func TestNoTokenWithinMaxWaitSendsNothing(t *testing.T) {
	limits := config.DefaultLimits
	limits.Burst, limits.MaxWait = 1, 0
	h := newHarnessWith(t, limits)
	h.imported(t)
	h.fake.on(pPost, fixture(t, "post.json"))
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
	h.fake.on(pPost, fixture(t, "post.json"))
	if err := h.run(t, opPost); err != nil {
		t.Fatal(err)
	}
	h.clock.onSleep = func() { h.markDead(t) }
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
	for name, refusal := range map[string]reply{"login required": loginRequired, "challenge": challenge} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t)
			h.fake.on(pPost, refusal, fixture(t, "post.json"))
			err := h.runFunc(t, opPost, func(ctx context.Context, sess *goinstagram.Session) error {
				if _, err := h.s.ImportAccount(ctx, testAccount, newLine); err != nil {
					t.Fatal(err)
				}
				return ops[opPost].run(ctx, sess)
			})
			wantError(t, err, "upstream: instagram session replaced during the call; retry")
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
	h.fake.on(pPost, fixture(t, "post.json"), badRequest, tooMany)
	for range 3 {
		h.run(t, opPost)
	}
	var got []map[string]any
	for line := range strings.Lines(h.logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatal(err)
		}
		if rec["msg"] == "instagram call" {
			got = append(got, rec)
		}
	}
	want := []map[string]any{
		{"ok": true, "status": 0.0, "rate_limited": false},
		{"ok": false, "status": 400.0, "rate_limited": false},
		{"ok": false, "status": 429.0, "rate_limited": true},
	}
	if len(got) != len(want) {
		t.Fatalf("lines = %v, want %d", got, len(want))
	}
	for i, w := range want {
		if got[i]["level"] != "DEBUG" || got[i]["account"] != testAccount || got[i]["op"] != opPost ||
			got[i]["ok"] != w["ok"] || got[i]["status"] != w["status"] || got[i]["rate_limited"] != w["rate_limited"] {
			t.Errorf("line %d = %v, want %v", i, got[i], w)
		}
	}
}

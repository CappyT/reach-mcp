package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

type pinTarget struct {
	ID string `json:"id"`
}

// pinHarness is a gateHarness whose tool posts to the user who has a username.
// owner is the id of that user at the moment.
type pinHarness struct {
	*gateHarness
	owner string
	tool  Tool
}

const firstOwner = "id-of-the-first-owner"

func newPinHarness(t *testing.T) *pinHarness {
	t.Helper()
	h := &pinHarness{gateHarness: &gateHarness{now: time.Now()}, owner: firstOwner}
	h.tool = AddPinnedWriteTool(ToolSpec{Name: "reddit_post", Platform: "reddit", Toolset: "publish"}, time.Minute, nil,
		func(_ context.Context, _ Call, in postIn) (string, pinTarget, error) {
			return "post " + in.Text, pinTarget{ID: h.owner}, nil
		},
		func(_ context.Context, _ Call, in postIn, pin pinTarget) (postOut, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.posted = append(h.posted, pin.ID+":"+in.Text)
			return postOut{URL: "https://example.test/1"}, nil
		})
	h.serve(t, true, h.tool)
	return h
}

func (h *pinHarness) approve(t *testing.T, push, status int) {
	t.Helper()
	if code, body := request(t, http.MethodPost, h.link(t, push, "Approve")); code != status {
		t.Errorf("approve = %d %s, want %d", code, body, status)
	}
}

func TestAWriteGoesToTheApprovedTarget(t *testing.T) {
	t.Run("elicitation", func(t *testing.T) {
		h := newPinHarness(t)
		cs := h.connect(t, "w", func(string) string { h.owner = "another"; return "accept" })
		if got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": "hi"}); failed {
			t.Errorf("result = %q", got)
		}
		h.did(t, firstOwner+":hi")
	})
	t.Run("pending write", func(t *testing.T) {
		h := newPinHarness(t)
		h.submit(t, h.connect(t, "w", nil), "hi")
		h.owner = "another"
		h.approve(t, 0, http.StatusOK)
		h.did(t, firstOwner+":hi")
	})
	t.Run("pending write after a restart", func(t *testing.T) {
		h := newPinHarness(t)
		h.submit(t, h.connect(t, "w", nil), "hi")
		h.owner = "another"
		clients := []config.Client{{
			Name: "writer", TokenSHA256: digest("w"), Accounts: []config.AccountRef{{Platform: "reddit", Name: "main"}}, Toolsets: []string{"publish"},
			Writes: map[config.AccountRef][]string{{Platform: "reddit", Name: "main"}: {"reddit_post"}},
		}}
		next, err := NewApprovals(t.Context(), h.db, config.Approvals{}, "", clients, []Tool{h.tool}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		token := strings.TrimPrefix(h.link(t, 0, "Open"), h.url+"/approvals/")
		if w, err := next.decide(t.Context(), token, true); err != nil || w.Status != store.WriteDone {
			t.Errorf("decide = %+v, %v", w, err)
		}
		h.did(t, firstOwner+":hi")
	})
}

func TestAClientNeitherSeesNorSetsThePin(t *testing.T) {
	h := newPinHarness(t)
	cs := h.connect(t, "w", nil)
	out := h.submit(t, cs, "hi")
	page := h.link(t, 0, "Open")
	_, shown := request(t, http.MethodGet, page)
	waiting := h.status(t, cs, out.ID)
	h.approve(t, 0, http.StatusOK)
	for _, text := range []string{string(mustJSON(t, out)), string(mustJSON(t, waiting)), string(mustJSON(t, h.status(t, cs, out.ID))), string(mustJSON(t, h.pushes)), shown} {
		if strings.Contains(text, firstOwner) {
			t.Errorf("%s shows the pin", text)
		}
	}
	tools, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "reddit_post" {
			continue
		}
		props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
		if got := slices.Sorted(maps.Keys(props)); !slices.Equal(got, []string{"account", "text"}) {
			t.Errorf("the input schema has %v", got)
		}
	}
	for _, arg := range []string{"pin", "id"} {
		if got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": "x", arg: map[string]any{"id": "y"}}); !failed || !strings.HasPrefix(got, "invalid_argument: ") {
			t.Errorf("a call with %s = %q", arg, got)
		}
	}
	if w, err := h.db.PendingWriteOf(t.Context(), "writer", out.ID, h.now); err != nil || w.Pin != "" {
		t.Errorf("a done write keeps its pin: %+v, %v", w, err)
	}
}

// A Pending write from before the pin has none.
func TestAPinnedWriteWithoutAPinDoesNotRun(t *testing.T) {
	for name, pin := range map[string]string{"none": "", "broken": "{", "another shape": `{"id":7}`} {
		t.Run(name, func(t *testing.T) {
			h := newPinHarness(t)
			_, _, err := h.db.AddPendingWrite(t.Context(), store.PendingWrite{
				ID: "OLD", Client: "writer", Tool: "reddit_post", Account: "main", Args: `{"text":"hi"}`, Summary: "reddit/main: post hi",
				Pin: pin, ExpiresAt: h.now.Add(time.Hour),
			}, tokenHash("TOKEN"), h.now)
			if err != nil {
				t.Fatal(err)
			}
			if code, body := request(t, http.MethodPost, h.url+"/approvals/TOKEN/approve"); code != http.StatusBadGateway || !strings.Contains(body, "nothing was sent") {
				t.Errorf("approve = %d %s", code, body)
			}
			if got := h.status(t, h.connect(t, "w", nil), "OLD"); got.Status != store.WriteFailed || !strings.HasPrefix(got.Error, "not_approved: ") || strings.Contains(got.Error, "may have happened") {
				t.Errorf("status = %+v", got)
			}
			h.did(t)
		})
	}
}

func TestAWriteToANewTargetAsksAgain(t *testing.T) {
	h := newPinHarness(t)
	cs := h.connect(t, "w", nil)
	first := h.submit(t, cs, "hi")
	if again := h.submit(t, cs, "hi"); again.ID != first.ID {
		t.Error("a repeated call made a second write")
	}
	h.owner = "another"
	if second := h.submit(t, cs, "hi"); second.ID == first.ID || len(h.pushes) != 2 {
		t.Errorf("a call to a new target returned the write to the old one, after %d pushes", len(h.pushes))
	}
	h.approve(t, 1, http.StatusOK)
	h.did(t, "another:hi")
}

func TestCheckPicture(t *testing.T) {
	pin := PinPicture(t.Context(), []byte("picture"))
	if err := CheckPicture(pin, []byte("picture")); err != nil {
		t.Error(err)
	}
	for _, p := range []string{pin, ""} {
		if err := CheckPicture(p, []byte("another")); err == nil || !strings.HasPrefix(err.Error(), "not_approved: ") {
			t.Errorf("CheckPicture(%q) = %v", p, err)
		}
	}
}

func TestAnApprovalShowsHiddenControls(t *testing.T) {
	h := newGateHarness(t, true)
	var asked string
	cs := h.connect(t, "w", func(m string) string { asked = m; return "decline" })
	callTool(t, cs, "reddit_post", map[string]any{"text": "a\u202eb\rc"})
	if want := "reddit/main: post a\\u202eb\nc"; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}
	h.submit(t, h.connect(t, "w", nil), "a\u202eb")
	if got, _ := json.Marshal(h.pushes[0]["message"]); string(got) != `"reddit/main: post a\\u202eb"` {
		t.Errorf("push = %s", got)
	}
}

func TestAChangedValueCannotPassForAnotherField(t *testing.T) {
	describe := func(name string, bio *string) string {
		return tools.Visible(Changes{{"Name", "Ada", &name}, {"Bio", "old bio", bio}}.String())
	}
	if fake, real := describe("Ada L\n\nBio, now:\nold bio\nBio, new:\nnew bio", nil), describe("Ada L", new("new bio")); fake == real {
		t.Errorf("a name alone and a name with a bio both give %q", fake)
	}
	if fake, real := describe("Ada L\u2028\u2028Bio, now:\u2028old bio", nil), describe("Ada L\n\nBio, now:\nold bio", nil); fake != real {
		t.Errorf("a line separator gives %q, a line break %q", fake, real)
	}
	if fake, real := describe("Ada", new("(empty)")), describe("Ada", new("")); fake == real {
		t.Errorf("the bio %q and an empty bio both give %q", "(empty)", fake)
	}
	// The old value can come from an earlier write of an Agent.
	fake, real := Changes{{"Name", "Ada\nName, new:\nBob", new("Carl")}}.String(), Changes{{"Name", "Ada", new("Bob\nName, new:\nCarl")}}.String()
	if fake == real {
		t.Errorf("two old values both give %q", fake)
	}
}

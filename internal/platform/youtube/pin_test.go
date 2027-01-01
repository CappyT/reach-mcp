package youtube

import (
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/tools"
)

// switchChannel makes testAccount act as otherChannel.
func (h *harness) switchChannel(t *testing.T) {
	t.Helper()
	h.fake.on(pAccounts, channelList("Bob"))
	h.fake.on(pMe, accountMenu("Bob", otherChannel))
	if _, err := h.s.ImportAccount(t.Context(), otherAccount, newLine); err != nil {
		t.Fatal(err)
	}
	h.s.mu.Lock()
	defer h.s.mu.Unlock()
	h.s.cache[testAccount] = h.s.cache[otherAccount]
}

func TestAWriteRunsOnlyAsTheChannelThatTheOwnerApproved(t *testing.T) {
	for name, tc := range map[string]struct {
		tool string
		args map[string]any
	}{
		"comment": {"youtube_create_comment", map[string]any{"video": testVideo, "text": "Hi"}},
		"reply":   {"youtube_create_comment", map[string]any{"video": testVideo, "text": "Hi", "reply_to": "c1"}},
		"edit":    {"youtube_edit_comment", map[string]any{"video": testVideo, "comment_id": "c1", "text": "Hi"}},
		"delete":  {"youtube_delete_comment", map[string]any{"video": testVideo, "comment_id": "c1"}},
		"post":    {"youtube_create_post", map[string]any{"text": "Hi"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, s := writeHarness(t)
			h.fake.on(pNext, commentSection(comment{id: "c1", text: "x", own: true}))
			for _, op := range []string{pCreate, pReply, pEdit, pDelete} {
				h.fake.on(op, written("c1"))
			}
			for _, channel := range []string{ownChannel, otherChannel} {
				h.fake.on("browse "+channel, in(`"contents":{"createBackstagePostParams":"P-POST"}`))
			}
			h.fake.on(pPost, in(`"actions":[{"backstagePostRenderer":{"postId":"Ugk1"}}]`))
			var before int
			s.OnAsk = func() {
				h.switchChannel(t)
				before = len(h.fake.sent())
			}
			if text := s.Failed(t, tc.tool, tc.args, tools.CodeNotApproved); !strings.Contains(text, "nothing was sent") {
				t.Errorf("error = %q", text)
			}
			if n := len(h.fake.sent()) - before; n != 0 {
				t.Errorf("sent %d requests as the other channel, want none", n)
			}
		})
	}
}

func TestAnEditReplacesOnlyTheTextThatTheOwnerSaw(t *testing.T) {
	h, s := writeHarness(t)
	h.fake.on(pNext, commentSection(comment{id: "c1", text: "Old", own: true}))
	h.fake.on(pEdit, written("c1"))
	s.OnAsk = func() { h.fake.on(pNext, commentSection(comment{id: "c1", text: "Fixed by hand", own: true})) }
	text := s.Failed(t, "youtube_edit_comment", map[string]any{"video": testVideo, "comment_id": "c1", "text": "New"}, tools.CodeNotApproved)
	if !strings.Contains(text, "the comment changed after the Approval: nothing was sent. Repeat the call to ask again") {
		t.Errorf("error = %q", text)
	}
	for _, r := range h.fake.sent() {
		if r.op == pEdit {
			t.Error("the tool sent the edit")
		}
	}
}

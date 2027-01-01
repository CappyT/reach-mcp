package server

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/CappyT/reach-mcp/internal/store"
)

// newPictureHarness serves a tool whose writes have the pictures "first" and
// "second". It returns their digests, as the last describe call pinned them.
func newPictureHarness(t *testing.T) (*gateHarness, *[]string) {
	t.Helper()
	h, pinned := &gateHarness{now: time.Now()}, &[]string{}
	h.serve(t, true, AddPinnedWriteTool(ToolSpec{Name: "reddit_post", Platform: "reddit", Toolset: "publish"}, time.Minute, nil,
		func(ctx context.Context, _ Call, in postIn) (string, []string, error) {
			*pinned = []string{PinPicture(ctx, []byte("first")), PinPicture(ctx, []byte("second"))}
			return "post " + in.Text, *pinned, nil
		},
		func(_ context.Context, _ Call, in postIn, _ []string) (postOut, error) {
			if in.Text == "slow" {
				return postOut{}, context.DeadlineExceeded
			}
			return postOut{URL: "https://example.test/1"}, nil
		}))
	return h, pinned
}

func get(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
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
	return resp, body
}

var imgSrc = regexp.MustCompile(`<img src="([^"]*)"`)

func TestThePageShowsThePinnedPictures(t *testing.T) {
	h, pinned := newPictureHarness(t)
	h.submit(t, h.connect(t, "w", nil), "hi")
	page := h.link(t, 0, "Open")
	resp, body := get(t, page)
	if got, want := resp.Header.Get("Content-Security-Policy"), pagePolicy+"; img-src 'self'"; got != want {
		t.Errorf("policy = %q, want %q", got, want)
	}
	var shown []string
	for _, m := range imgSrc.FindAllSubmatch(body, -1) {
		resp, jpeg := get(t, h.url+"/approvals/"+string(m[1]))
		if resp.StatusCode != http.StatusOK || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s = HTTP %d with %v", m[1], resp.StatusCode, resp.Header)
		}
		checkPageHeaders(t, resp.Header, "image/jpeg")
		shown = append(shown, pictureDigest(jpeg))
	}
	if !slices.Equal(shown, *pinned) {
		t.Errorf("the page shows %v, want %v", shown, *pinned)
	}
	for _, url := range []string{h.url + "/approvals/WRONG/pictures/1", page + "/pictures/0", page + "/pictures/3", page + "/pictures/x"} {
		resp, body := get(t, url)
		if resp.StatusCode != http.StatusNotFound || string(body) != "no such write\n" {
			t.Errorf("%s = HTTP %d %q", url, resp.StatusCode, body)
		}
		checkPageHeaders(t, resp.Header, "text/plain; charset=utf-8")
	}
}

func TestAWriteWithPicturesHasNoApproveButton(t *testing.T) {
	h, _ := newPictureHarness(t)
	h.submit(t, h.connect(t, "w", nil), "hi")
	if h.link(t, 0, "Approve") != "" || h.link(t, 0, "Open") == "" || h.link(t, 0, "Reject") == "" {
		t.Errorf("actions = %v", h.pushes[0]["actions"])
	}
}

func TestAnEndedWriteHasNoPictures(t *testing.T) {
	for name, tc := range map[string]struct{ text, path, status string }{
		"approved": {"hi", "/approve", store.WriteDone},
		"failed":   {"slow", "/approve", store.WriteFailed},
		"rejected": {"hi", "/reject", store.WriteRejected},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := newPictureHarness(t)
			out := h.submit(t, h.connect(t, "w", nil), tc.text)
			page := h.link(t, 0, "Open")
			request(t, http.MethodPost, page+tc.path)
			if w, err := h.db.PendingWriteOf(t.Context(), "writer", out.ID, h.now); err != nil || w.Status != tc.status || w.Pictures != 0 {
				t.Errorf("write = %+v, %v", w, err)
			}
			if resp, _ := get(t, page+"/pictures/1"); resp.StatusCode != http.StatusNotFound {
				t.Errorf("picture = HTTP %d", resp.StatusCode)
			}
			resp, body := get(t, page)
			if bytes.Contains(body, []byte("<img")) {
				t.Errorf("page = %s", body)
			}
			checkPageHeaders(t, resp.Header, "text/html; charset=utf-8")
		})
	}
}

func TestPicturesAreDeletedAtTheExpiryWithoutACall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "reach.db")
		pictures := func(db *store.DB, id string) int {
			w, err := db.PendingWriteOf(t.Context(), "writer", id, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return w.Pictures
		}
		// start runs a server process, and stop ends it.
		start := func() (db *store.DB, stop func()) {
			db, err := store.Open(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			go DropExpiredPictures(ctx, db, slog.New(slog.DiscardHandler))
			synctest.Wait()
			return db, func() {
				cancel()
				synctest.Wait()
				db.Close()
			}
		}
		add := func(db *store.DB, id string) {
			w := store.PendingWrite{ID: id, Client: "writer", Tool: "x", Args: id, JPEGs: [][]byte{[]byte("first")}, ExpiresAt: time.Now().Add(pendingLife)}
			if _, _, err := db.AddPendingWrite(t.Context(), w, []byte(id), time.Now()); err != nil {
				t.Fatal(err)
			}
		}

		db, stop := start()
		add(db, "A")
		time.Sleep(pendingLife - time.Second)
		synctest.Wait()
		if n := pictures(db, "A"); n != 1 {
			t.Errorf("%d pictures before the expiry, want 1", n)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if n := pictures(db, "A"); n != 0 {
			t.Errorf("%d pictures at the expiry, want none", n)
		}

		add(db, "B")
		stop()
		time.Sleep(pendingLife)
		db, stop = start()
		if n := pictures(db, "B"); n != 0 {
			t.Errorf("%d pictures after a restart, want none", n)
		}
		stop()
	})
}

func TestTheDialogShowsTextOnly(t *testing.T) {
	h, _ := newPictureHarness(t)
	var asked string
	cs := h.connect(t, "w", func(m string) string { asked = m; return "accept" })
	if got, failed := callTool(t, cs, "reddit_post", map[string]any{"text": "hi"}); failed || asked != "reddit/main: post hi" {
		t.Errorf("asked %q, result %q", asked, got)
	}
}

func TestCheckOld(t *testing.T) {
	old := Changes{{"Name", "Ada", new("Eve")}, {"Bio", "Maths", nil}}
	for name, tc := range map[string]struct {
		now  Changes
		err  error
		want string
	}{
		"same":                   {old, nil, ""},
		"another new value":      {Changes{{"Name", "Ada", new("Bob")}}, nil, ""},
		"a field that stays":     {Changes{{"Name", "Ada", new("Eve")}, {"Bio", "Poetry", nil}}, nil, ""},
		"another old value":      {Changes{{"Name", "Ida", new("Eve")}}, nil, "not_approved: the profile changed after the Approval: nothing was sent. Repeat the call to ask again"},
		"a read without an end":  {nil, context.DeadlineExceeded, "upstream: reddit did not answer a read before the write, and nothing was written: a retry is safe"},
		"a read without a cause": {nil, &unknownError{io.ErrUnexpectedEOF}, "upstream: reddit did not answer a read before the write, and nothing was written: a retry is safe"},
	} {
		err := CheckOld(old.Pin(), "profile", func() (Changes, error) { return tc.now, tc.err })
		got := ""
		if err != nil {
			got = unansweredWrite("reddit", err).Error()
		}
		if !strings.HasPrefix(got, tc.want) || (got == "") != (tc.want == "") {
			t.Errorf("%s = %q, want %q", name, got, tc.want)
		}
	}
}

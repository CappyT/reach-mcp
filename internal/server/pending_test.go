package server

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/store"
)

func renderPage(t *testing.T, status int, token string, pw *store.PendingWrite, err error) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/approvals/x", nil)
	r.SetPathValue("token", token)
	rec := httptest.NewRecorder()
	(&Approvals{logger: slog.New(slog.DiscardHandler)}).render(rec, r, status, pw, err)
	return rec
}

func checkPageHeaders(t *testing.T, got http.Header, contentType string) {
	t.Helper()
	for name, want := range map[string]string{
		"Cache-Control":           "no-store",
		"Referrer-Policy":         "no-referrer",
		"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'",
		"Content-Type":            contentType,
	} {
		if got.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, got.Get(name), want)
		}
	}
}

func TestApprovalPageOfEachStatus(t *testing.T) {
	const token = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	write := func(status string) store.PendingWrite {
		return store.PendingWrite{
			ID: "ID-NOT-SHOWN", Client: "writer", Tool: "reddit_post", Account: "reddit/main",
			Args: "ARGS-NOT-SHOWN", Summary: "reddit/main: post hello\n\nsecond line", Status: status, Result: "upstream: HTTP 500",
		}
	}
	bare := func(status string) store.PendingWrite { return store.PendingWrite{Status: status} }
	for name, tc := range map[string]struct {
		code int
		pw   store.PendingWrite
	}{
		"pending":      {http.StatusOK, write(store.WritePending)},
		"running":      {http.StatusConflict, write(store.WriteRunning)},
		"done":         {http.StatusOK, write(store.WriteDone)},
		"failed":       {http.StatusBadGateway, write(store.WriteFailed)},
		"rejected":     {http.StatusOK, write(store.WriteRejected)},
		"expired":      {http.StatusConflict, write(store.WriteExpired)},
		"pending_bare": {http.StatusOK, bare(store.WritePending)},
		"failed_bare":  {http.StatusBadGateway, bare(store.WriteFailed)},
	} {
		t.Run(name, func(t *testing.T) {
			rec := renderPage(t, tc.code, token, &tc.pw, nil)
			if rec.Code != tc.code {
				t.Errorf("status = %d, want %d", rec.Code, tc.code)
			}
			checkPageHeaders(t, rec.Header(), "text/html; charset=utf-8")
			want, err := os.ReadFile(filepath.Join("testdata", "approval", name+".html"))
			if err != nil {
				t.Fatal(err)
			}
			if got := rec.Body.String(); got != string(want) {
				t.Errorf("page = %q\nwant   %q", got, want)
			}
		})
	}
}

func TestApprovalPageWithPictures(t *testing.T) {
	pw := store.PendingWrite{
		Client: "writer", Tool: "reddit_post", Account: "reddit/main", Summary: "reddit/main: post hello\n\nsecond line",
		Status: store.WritePending, Pictures: 2,
	}
	want, err := os.ReadFile(filepath.Join("testdata", "approval", "pending_pictures.html"))
	if err != nil {
		t.Fatal(err)
	}
	if got := renderPage(t, http.StatusOK, "ABCDEFGHIJKLMNOPQRSTUVWXYZ", &pw, nil).Body.String(); got != string(want) {
		t.Errorf("page = %q\nwant   %q", got, want)
	}
}

func TestApprovalPageErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
		body string
	}{
		{store.ErrNoWrite, http.StatusNotFound, "no such write\n"},
		{errors.New("<disk>"), http.StatusInternalServerError, "internal error\n"},
	} {
		rec := renderPage(t, http.StatusOK, "T", nil, tc.err)
		if rec.Code != tc.code || rec.Body.String() != tc.body {
			t.Errorf("%v = %d %q, want %d %q", tc.err, rec.Code, rec.Body, tc.code, tc.body)
		}
		checkPageHeaders(t, rec.Header(), "text/plain; charset=utf-8")
	}
}

// A hostile value must give the page of a harmless one, with the escaped value
// in its place.
func TestApprovalPageEscapesHostileText(t *testing.T) {
	const marker = "MARKER"
	fields := map[string]func(*store.PendingWrite) *string{
		"client":  func(w *store.PendingWrite) *string { return &w.Client },
		"tool":    func(w *store.PendingWrite) *string { return &w.Tool },
		"account": func(w *store.PendingWrite) *string { return &w.Account },
		"summary": func(w *store.PendingWrite) *string { return &w.Summary },
		"result":  func(w *store.PendingWrite) *string { return &w.Result },
		"status":  func(w *store.PendingWrite) *string { return &w.Status },
	}
	for value, want := range map[string]string{
		`<script>alert(1)</script>`:  `&lt;script&gt;alert(1)&lt;/script&gt;`,
		`</title></pre></textarea>`:  `&lt;/title&gt;&lt;/pre&gt;&lt;/textarea&gt;`,
		`<!-- --> ]]> {{.Token}} %s`: `&lt;!-- --&gt; ]]&gt; {{.Token}} %s`,
		`" onload="x' y='`:           `&#34; onload=&#34;x&#39; y=&#39;`,
		`&lt; &amp;amp; &`:           `&amp;lt; &amp;amp;amp; &amp;`,
		"\na\r\nb\tc\n":              "\na\r\nb\tc\n",
		"javascript:alert(1)":        "javascript:alert(1)",
		"a\x00b":                     "a\uFFFDb",
		"a\xff\xc3<b":                "a\xff\xc3&lt;b",
		"a\u202eb\u2028c":            "a\u202eb\u2028c",
	} {
		for name, field := range fields {
			for _, status := range []string{store.WritePending, store.WriteFailed} {
				if name == "status" && status == store.WriteFailed {
					continue
				}
				plain, hostile := store.PendingWrite{Status: status}, store.PendingWrite{Status: status}
				*field(&plain), *field(&hostile) = marker, value
				page := renderPage(t, http.StatusOK, "T", &plain, nil).Body.String()
				shown := name != "summary" && name != "result" ||
					name == "summary" && status == store.WritePending ||
					name == "result" && status == store.WriteFailed
				if strings.Contains(page, marker) != shown {
					t.Errorf("%s of a %s write: shown = %v, want %v", name, status, !shown, shown)
				}
				got := renderPage(t, http.StatusOK, "T", &hostile, nil).Body.String()
				if wantPage := strings.ReplaceAll(page, marker, want); got != wantPage {
					t.Errorf("%s = %q of a %s write: page = %q\nwant %q", name, value, status, got, wantPage)
				}
			}
		}
	}
}

func TestApprovalPageEscapesHostileToken(t *testing.T) {
	for token, want := range map[string]string{
		"javascript:alert(1)": "javascript%3Aalert%281%29",
		"//evil.test/x":       "%2F%2Fevil.test%2Fx",
		`"><script>`:          "%22%3E%3Cscript%3E",
		"a?b#c d":             "a%3Fb%23c%20d",
		"a&b'c":               "a&amp;b%27c",
		"a\x00\xff\n\u202e":   "a%00%FF%0A%E2%80%AE",
		"%41":                 "%2541",
	} {
		page := renderPage(t, http.StatusOK, token, &store.PendingWrite{Status: store.WritePending}, nil).Body.String()
		for _, path := range []string{"/approve", "/reject"} {
			if form := `<form method="post" action="` + want + path + `">`; !strings.Contains(page, form) {
				t.Errorf("token %q: the page has no %s\n%s", token, form, page)
			}
		}
	}
}

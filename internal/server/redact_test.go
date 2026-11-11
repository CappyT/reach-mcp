package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/platform/reddit"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

const (
	cookie = "cookie-0123456789-secret"
	// jwtPrefix starts every token the fake mints: base64url of {"alg":.
	jwtPrefix = "eyJhbGci"
)

func TestHandlerRedactsEveryValue(t *testing.T) {
	r := server.NewRedactor()
	r.Add("abc", "abcdef", "")
	var buf bytes.Buffer
	logger := slog.New(r.Handler(slog.NewJSONHandler(&buf, nil))).With("bound", "x abcdef")
	logger.WithGroup("g").Info("msg abc",
		"s", "abcdef!",
		"err", errors.New("failed with abc"),
		slog.Group("inner", "v", "abc"),
		"any", []string{"abcdef"},
		"n", 42)
	out := buf.String()
	if strings.Contains(out, "abc") {
		t.Errorf("a secret reached the log: %s", out)
	}
	for _, want := range []string{`"msg":"msg [REDACTED]"`, `"bound":"x [REDACTED]"`, `"s":"[REDACTED]!"`, `"n":42`} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %s: %s", want, out)
		}
	}
}

type secretHarness struct {
	fake     *reddittest.Fake
	sessions *reddit.Sessions
	logs     *bytes.Buffer
	admin    http.Handler
}

func newSecretHarness(t *testing.T) *secretHarness {
	t.Helper()
	h := &secretHarness{fake: reddittest.New(t), logs: &bytes.Buffer{}}
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	r := server.NewRedactor()
	logger := slog.New(r.Handler(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	h.sessions, err = reddit.NewSessions(db, logger, r.Add, h.fake.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	h.admin = server.NewAdminHandler(map[string]server.AccountAdmin{"reddit": h.sessions}, logger)
	return h
}

func (h *secretHarness) checkClean(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range append(texts, h.logs.String()) {
		if strings.Contains(s, cookie) || strings.Contains(s, jwtPrefix) {
			t.Errorf("a cookie or token value leaked: %s", s)
		}
	}
}

// echo is an auth error body that repeats the cookie, as a careless
// upstream might.
const echo = `{"error":{"code":"INVALID","message":"bad cookie reddit_session=` + cookie + `"}}`

func TestFailedMintLeaksNoSecret(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		h := newSecretHarness(t)
		h.fake.SetTokenTTL(30 * time.Minute)
		h.fake.SetCookieUser(cookie, "JDoe42")
		if _, err := h.sessions.ImportAccount(t.Context(), "JDoe42", cookie); err != nil {
			t.Fatal(err)
		}
		h.fake.SetMint(&reddittest.Response{Status: status, Body: echo})

		_, err := h.sessions.Session(t.Context(), "JDoe42")
		if err == nil {
			t.Fatalf("HTTP %d: Session succeeded", status)
		}
		h.checkClean(t, err.Error())

		found := false
		for line := range strings.Lines(h.logs.String()) {
			var rec map[string]any
			if json.Unmarshal([]byte(line), &rec) != nil || rec["msg"] != "reddit token mint failed" {
				continue
			}
			found = true
			if rec["account"] != "JDoe42" || rec["status"] != float64(status) {
				t.Errorf("HTTP %d: mint log line = %s", status, line)
			}
		}
		if !found {
			t.Errorf("HTTP %d: no mint log line:\n%s", status, h.logs)
		}
	}
}

func TestFailedImportLeaksNoSecret(t *testing.T) {
	h := newSecretHarness(t)
	h.fake.SetMint(&reddittest.Response{Status: http.StatusUnauthorized, Body: echo})
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/accounts/reddit/JDoe42", strings.NewReader(cookie))
	h.admin.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("import of a rejected cookie succeeded")
	}
	h.checkClean(t, rec.Body.String())
	if !strings.Contains(h.logs.String(), "account import failed") {
		t.Errorf("the failed import was not logged:\n%s", h.logs)
	}
}

package reddit

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-reddit"
	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
	"github.com/CappyT/go-reddit/users"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/store"
)

type harness struct {
	fake    *reddittest.Fake
	db      *store.DB
	path    string
	logs    *bytes.Buffer
	secrets []string
	s       *Sessions
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{fake: reddittest.New(t), path: filepath.Join(t.TempDir(), "reach.db"), logs: &bytes.Buffer{}}
	db, err := store.Open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h.db = db
	logger := slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.s, err = NewSessions(db, logger, func(v ...string) { h.secrets = append(h.secrets, v...) }, h.fake.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// imported stores user with a cookie whose tokens expire inside go-reddit's
// refresh window, so every Session call mints again.
func (h *harness) imported(t *testing.T, user string) {
	t.Helper()
	h.fake.SetTokenTTL(30 * time.Minute)
	cookie := "cookie-" + strings.ToLower(user)
	h.fake.SetCookieUser(cookie, user)
	if _, err := h.s.client.ImportSession(t.Context(), user, cookie); err != nil {
		t.Fatalf("import %s: %v", user, err)
	}
}

func wantCode(t *testing.T, err error, code string) *CodeError {
	t.Helper()
	ce, ok := errors.AsType[*CodeError](err)
	if !ok || ce.Code != code {
		t.Fatalf("err = %v, want code %s", err, code)
	}
	if !strings.HasPrefix(err.Error(), code+": ") {
		t.Fatalf("message %q does not start with %s:", err.Error(), code)
	}
	return ce
}

func TestDeadPredicatesMarkTheAccount(t *testing.T) {
	tests := map[string]struct {
		breakIt func(h *harness)
		// call fails one request for JDoe42; nil means Session itself.
		call func(t *testing.T, h *harness) error
	}{
		"bad credentials": {breakIt: func(h *harness) {
			h.fake.SetMint(&reddittest.Response{Status: 401, Body: `{"error":{"code":"INCORRECT_USERNAME_OR_PASSWORD"}}`})
		}},
		"no session cookie": {breakIt: func(h *harness) {
			h.fake.SetMint(&reddittest.Response{Status: 400, Body: `{"error":{"code":"NO_SESSION_COOKIE"}}`})
		}},
		"unexpected subject": {breakIt: func(h *harness) { h.fake.SetSubject(auth.SubjectLoid) }},
		"gql not authenticated": {
			breakIt: func(h *harness) {
				h.fake.SetOperation("GetRedditorIdAndUsername", reddittest.Response{
					Status: 401, Body: `{"errors":[{"message":"no","extensions":{"code":"NOT_AUTHENTICATED"}}]}`,
				})
			},
			call: func(t *testing.T, h *harness) error {
				sess, err := h.s.Session(t.Context(), "JDoe42")
				if err != nil {
					t.Fatalf("Session: %v", err)
				}
				_, _, err = users.Whoami(t.Context(), sess.GQL())
				if !errors.Is(err, gql.ErrNotAuthenticated) {
					t.Fatalf("Whoami = %v, want ErrNotAuthenticated", err)
				}
				return h.s.Check(t.Context(), "JDoe42", h.s.Generation("JDoe42"), err)
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t, "JDoe42")
			tc.breakIt(h)

			var err error
			if tc.call != nil {
				err = tc.call(t, h)
			} else {
				_, err = h.s.Session(t.Context(), "JDoe42")
			}
			wantCode(t, err, CodeNeedsImport)
			if !strings.Contains(err.Error(), `"JDoe42" needs a new cookie import`) {
				t.Errorf("message %q does not name the Account", err)
			}

			before := h.fake.Requests()
			_, err = h.s.Session(t.Context(), "JDoe42")
			wantCode(t, err, CodeNeedsImport)
			if got := h.fake.Requests(); got != before {
				t.Errorf("a dead Account sent %d requests to Reddit", got-before)
			}
			if n := strings.Count(h.logs.String(), "reddit account needs a new cookie import"); n != 1 {
				t.Errorf("dead transition logged %d times, want 1:\n%s", n, h.logs)
			}
		})
	}
}

func TestTransientFailuresDoNotMark(t *testing.T) {
	tests := map[string]struct {
		status int
		code   string
		is     error
	}{
		"503": {http.StatusServiceUnavailable, CodeUpstream, nil},
		"429": {http.StatusTooManyRequests, CodeRateLimited, auth.ErrRateLimited},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.imported(t, "JDoe42")
			h.fake.SetMint(&reddittest.Response{Status: tc.status, Body: `{"error":{"message":"busy"}}`})

			_, err := h.s.Session(t.Context(), "JDoe42")
			wantCode(t, err, tc.code)
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("err = %v does not wrap %v", err, tc.is)
			}
			if since, _ := h.db.DeadSince(t.Context(), platform, "JDoe42"); !since.IsZero() {
				t.Fatalf("HTTP %d marked the Account dead", tc.status)
			}

			h.fake.SetMint(nil)
			mints := h.fake.Mints()
			if _, err := h.s.Session(t.Context(), "JDoe42"); err != nil {
				t.Fatalf("Session after recovery: %v", err)
			}
			if h.fake.Mints() == mints {
				t.Error("the next call did not reach Reddit")
			}
		})
	}
}

func TestSecondAccountKeepsWorking(t *testing.T) {
	h := newHarness(t)
	h.imported(t, "JDoe42")
	h.imported(t, "Other")
	if _, err := h.db.MarkDead(t.Context(), platform, "JDoe42", "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Session(t.Context(), "JDoe42"); err == nil {
		t.Fatal("dead Account resolved")
	}
	sess, err := h.s.Session(t.Context(), "Other")
	if err != nil {
		t.Fatalf("Session(Other): %v", err)
	}
	if _, who, err := users.Whoami(t.Context(), sess.GQL()); err != nil || who != "Other" {
		t.Fatalf("Whoami = %q, %v", who, err)
	}
}

func TestUnknownAccountNeedsImport(t *testing.T) {
	h := newHarness(t)
	_, err := h.s.Session(t.Context(), "JDoe42")
	wantCode(t, err, CodeNeedsImport)
	if !strings.Contains(err.Error(), "not imported") {
		t.Errorf("message = %q", err)
	}
	if n := h.fake.Requests(); n != 0 {
		t.Errorf("sent %d requests", n)
	}
}

func TestFailedStateSaveIsInternal(t *testing.T) {
	h := newHarness(t)
	h.imported(t, "JDoe42")
	failSaves(t, h.path)

	_, err := h.s.Session(t.Context(), "JDoe42")
	wantCode(t, err, CodeInternal)
	if !errors.Is(err, store.ErrNotSaved) {
		t.Errorf("err = %v does not wrap ErrNotSaved", err)
	}
	if !strings.Contains(h.logs.String(), `"level":"ERROR","msg":"reddit session state not saved"`) {
		t.Errorf("no error log for the failed save:\n%s", h.logs)
	}
}

// failSaves makes every later write of platform_state fail, through a second
// connection to the same file.
func failSaves(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(),
		`CREATE TRIGGER fail_save BEFORE UPDATE ON platform_state BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceIdentityIsRegisteredAsSecret(t *testing.T) {
	h := newHarness(t)
	h.imported(t, "JDoe42")
	st, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]string{
		"AndroidID": st.Identity.AndroidID,
		"VendorID":  st.Identity.VendorID,
		"SessionID": st.Identity.SessionID,
	} {
		if v == "" || !slices.Contains(h.secrets, v) {
			t.Errorf("%s %q is not registered with the redactor", name, v)
		}
	}
}

func TestRequestsAskForTheOriginalText(t *testing.T) {
	h := newHarness(t)
	var got string
	opts := h.fake.Options()
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if v := r.Header.Get("X-APOLLO-OPERATION-NAME"); v != "" {
			got = r.Header.Get("X-Reddit-Translations")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	s, err := NewSessions(h.db, slog.New(slog.DiscardHandler), func(...string) {}, append(opts, reddit.WithHTTPClient(hc))...)
	if err != nil {
		t.Fatal(err)
	}
	h.fake.SetCookieUser("cookie", "JDoe42")
	if _, err := s.ImportAccount(t.Context(), "JDoe42", "cookie"); err != nil {
		t.Fatal(err)
	}
	if got != "disabled" {
		t.Errorf("X-Reddit-Translations = %q, want disabled", got)
	}
}

// In a shared database a call must keep its lock until the rotated cookie of a
// mint is saved, also when its context ends during the mint.
func TestSharedSessionWaitsForItsMint(t *testing.T) {
	h := newHarness(t)
	h.imported(t, "JDoe42")
	db, err := store.OpenShared(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		cancel()
		time.Sleep(50 * time.Millisecond) // the caller sees the end of ctx first
		return http.DefaultTransport.RoundTrip(r)
	})}
	s, err := NewSessions(db, slog.New(slog.DiscardHandler), func(...string) {}, append(h.fake.Options(), reddit.WithHTTPClient(hc))...)
	if err != nil {
		t.Fatal(err)
	}
	before, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, "JDoe42"); err != nil {
		t.Fatalf("Session: %v", err)
	}
	after, err := h.s.state.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !after.Accounts["JDoe42"].UpdatedAt.After(before.Accounts["JDoe42"].UpdatedAt) {
		t.Error("Session returned before the mint was saved")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

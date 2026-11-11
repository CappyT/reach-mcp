package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CappyT/go-reddit/users"

	"github.com/CappyT/reach-mcp/internal/platform/reddit"
	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

type adminHarness struct {
	fake     *reddittest.Fake
	db       *store.DB
	dbPath   string
	sessions *reddit.Sessions
	socket   string
}

// newAdminHarness serves the admin socket in the test process, with the
// Reddit adapter on the fake.
func newAdminHarness(t *testing.T) *adminHarness {
	t.Helper()
	dir := t.TempDir()
	h := &adminHarness{fake: reddittest.New(t), socket: filepath.Join(dir, "admin.sock"), dbPath: filepath.Join(dir, "reach.db")}
	db, err := store.Open(t.Context(), h.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	h.db = db
	logger := slog.New(slog.DiscardHandler)
	h.sessions, err = reddit.NewSessions(db, logger, func(...string) {}, h.fake.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := server.ListenAdmin(h.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: server.NewAdminHandler(map[string]server.AccountAdmin{"reddit": h.sessions}, logger)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return h
}

func (h *adminHarness) run(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := runAccount(t.Context(), append(args, "--admin-socket", h.socket), strings.NewReader(stdin), &out, io.Discard)
	return out.String(), err
}

func (h *adminHarness) whoami(t *testing.T, account string) string {
	t.Helper()
	sess, err := h.sessions.Session(t.Context(), account)
	if err != nil {
		t.Fatalf("Session(%s): %v", account, err)
	}
	_, who, err := users.Whoami(t.Context(), sess.GQL())
	if err != nil {
		t.Fatalf("Whoami: %v", err)
	}
	return who
}

func TestAccountImportValidCookie(t *testing.T) {
	h := newAdminHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")

	out, err := h.run(t, "  reddit_session=cookie-a\n", "import", "reddit", "--account", "jdoe42")
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if out != "JDoe42\n" {
		t.Errorf("import printed %q, want JDoe42", out)
	}
	if who := h.whoami(t, "JDoe42"); who != "JDoe42" {
		t.Errorf("Whoami = %q after import", who)
	}
}

func TestAccountImportFromCookieFile(t *testing.T) {
	h := newAdminHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	file := filepath.Join(t.TempDir(), "cookie")
	if err := os.WriteFile(file, []byte("cookie-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := h.run(t, "", "import", "reddit", "--account", "JDoe42", "--cookie-file", file)
	if err != nil || out != "JDoe42\n" {
		t.Fatalf("import = %q, %v", out, err)
	}
}

func TestAccountImportCookieOfAnotherUser(t *testing.T) {
	h := newAdminHarness(t)
	h.fake.SetTokenTTL(30 * time.Minute)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	h.fake.SetCookieUser("cookie-b", "Other")
	if _, err := h.run(t, "cookie-a", "import", "reddit", "--account", "JDoe42"); err != nil {
		t.Fatal(err)
	}

	_, err := h.run(t, "cookie-b", "import", "reddit", "--account", "JDoe42")
	if err == nil {
		t.Fatal("import of another user's cookie succeeded")
	}
	for _, want := range []string{`"JDoe42"`, `"Other"`, "HTTP 409"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %s", err, want)
		}
	}
	if who := h.whoami(t, "JDoe42"); who != "JDoe42" {
		t.Errorf("existing Account answers as %q", who)
	}
	if got := h.fake.LastCookie(); got != "cookie-a" {
		t.Errorf("existing Account minted with cookie %q, want the old one", got)
	}
}

func TestAccountImportRejectedCookie(t *testing.T) {
	h := newAdminHarness(t)
	_, err := h.run(t, "unknown-cookie", "import", "reddit", "--account", "JDoe42")
	if err == nil || !strings.Contains(err.Error(), "rejected the cookie with HTTP 401") {
		t.Fatalf("err = %v, want the rejection reason", err)
	}
	accounts, err := h.sessions.ListAccounts(t.Context())
	if err != nil || len(accounts) != 0 {
		t.Fatalf("Accounts after a rejected import = %+v, %v", accounts, err)
	}
}

func TestAccountImportClearsDeadMark(t *testing.T) {
	h := newAdminHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	if _, err := h.run(t, "cookie-a", "import", "reddit", "--account", "JDoe42"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.MarkDead(t.Context(), "reddit", "JDoe42", "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Session(t.Context(), "JDoe42"); err == nil {
		t.Fatal("dead Account resolved")
	}

	h.fake.SetCookieUser("cookie-new", "JDoe42")
	if _, err := h.run(t, "cookie-new", "import", "reddit", "--account", "JDoe42"); err != nil {
		t.Fatal(err)
	}
	before := h.fake.Requests()
	if who := h.whoami(t, "JDoe42"); who != "JDoe42" {
		t.Errorf("Whoami = %q", who)
	}
	if h.fake.Requests() == before {
		t.Error("the call after the import did not reach Reddit")
	}
}

func TestAccountListShowsDeadAndSaveFailure(t *testing.T) {
	h := newAdminHarness(t)
	h.fake.SetCookieUser("cookie-a", "JDoe42")
	h.fake.SetCookieUser("cookie-b", "Other")
	for _, c := range [][2]string{{"cookie-a", "JDoe42"}, {"cookie-b", "Other"}} {
		if _, err := h.run(t, c[0], "import", "reddit", "--account", c[1]); err != nil {
			t.Fatal(err)
		}
	}

	out, err := h.run(t, "", "list")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var got []server.Account
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("list output %q: %v", out, err)
	}
	if len(got) != 2 || got[0].DeadSince != nil || got[0].SaveFailedAt != nil {
		t.Fatalf("list of healthy Accounts = %s", out)
	}
	if !strings.Contains(out, `"dead_since": null`) || !strings.Contains(out, `"save_failed_at": null`) {
		t.Errorf("list does not show the null fields:\n%s", out)
	}

	dead := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	if _, err := h.db.MarkDead(t.Context(), "reddit", "JDoe42", "test", dead); err != nil {
		t.Fatal(err)
	}
	h.fake.SetCookieUser("cookie-b2", "Other")
	failSaves(t, h.dbPath)
	if _, err := h.run(t, "cookie-b2", "import", "reddit", "--account", "Other"); err == nil ||
		!strings.Contains(err.Error(), "internal: session state not saved") {
		t.Fatalf("import with a failing store = %v", err)
	}

	out, err = h.run(t, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	byName := map[string]server.Account{}
	for _, a := range got {
		byName[a.Name] = a
	}
	if a := byName["JDoe42"]; a.DeadSince == nil || !a.DeadSince.Equal(dead) {
		t.Errorf("JDoe42 dead_since = %v, want %v", a.DeadSince, dead)
	}
	if a := byName["Other"]; a.DeadSince != nil || a.SaveFailedAt == nil {
		t.Errorf("Other = %+v, want alive with save_failed_at", a)
	}
}

// failSaves makes every later write of the platform state fail, through a
// second connection to the same file.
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

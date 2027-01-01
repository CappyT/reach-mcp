package session

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

func newStatus(t *testing.T) (*Status, *store.DB, *bytes.Buffer) {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "reach.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	logs := &bytes.Buffer{}
	return New(db, "linkedin", slog.New(slog.NewJSONHandler(logs, nil))), db, logs
}

func wantDead(t *testing.T, s *Status, account string, want bool) {
	t.Helper()
	since, err := s.DeadSince(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	if since.IsZero() == want {
		t.Errorf("DeadSince(%s) = %v, want dead %v", account, since, want)
	}
}

func TestRejectMarksTheAccountAndLogsOnce(t *testing.T) {
	s, _, logs := newStatus(t)
	wantDead(t, s, "main", false)
	for range 2 {
		if s.Reject(t.Context(), "main", s.Generation("main"), "session_expired", slog.Int("status", 401)) {
			t.Fatal("Reject reports a newer import")
		}
	}
	wantDead(t, s, "main", true)
	wantDead(t, s, "other", false)
	if n := strings.Count(logs.String(), "\n"); n != 1 {
		t.Errorf("log lines = %d, want 1:\n%s", n, logs)
	}
	for _, want := range []string{`"level":"ERROR"`, `"msg":"linkedin account needs a new cookie import"`, `"account":"main"`, `"reason":"session_expired"`, `"status":401`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log misses %s: %s", want, logs)
		}
	}
}

func TestRejectNamesTheLoginOfTelegram(t *testing.T) {
	_, db, logs := newStatus(t)
	New(db, "telegram", slog.New(slog.NewJSONHandler(logs, nil))).Reject(t.Context(), "main", 0, "session_expired")
	if want := `"msg":"telegram account needs a new login"`; !strings.Contains(logs.String(), want) {
		t.Errorf("log misses %s: %s", want, logs)
	}
}

func TestImportedClearsTheMark(t *testing.T) {
	s, _, _ := newStatus(t)
	s.Reject(t.Context(), "main", s.Generation("main"), "challenge")
	if err := s.Imported(t.Context(), "main"); err != nil {
		t.Fatal(err)
	}
	wantDead(t, s, "main", false)
}

func TestRejectAfterANewerImportMarksNothing(t *testing.T) {
	s, _, _ := newStatus(t)
	gen := s.Generation("main")
	if err := s.Imported(t.Context(), "main"); err != nil {
		t.Fatal(err)
	}
	if !s.Reject(t.Context(), "main", gen, "session_expired") {
		t.Error("Reject does not report the newer import")
	}
	wantDead(t, s, "main", false)
	if s.Reject(t.Context(), "main", s.Generation("main"), "session_expired") {
		t.Error("a rejection of the new session reports a newer import")
	}
	wantDead(t, s, "main", true)
}

func TestUnreadableMarkIsInternal(t *testing.T) {
	s, db, logs := newStatus(t)
	db.Close()
	_, err := s.DeadSince(t.Context(), "main")
	if e, ok := errors.AsType[*tools.Error](err); !ok || e.Code != tools.CodeInternal {
		t.Errorf("err = %v, want internal", err)
	}
	s.Reject(t.Context(), "main", s.Generation("main"), "challenge")
	if !strings.Contains(logs.String(), "linkedin dead flag not saved") {
		t.Errorf("no log line for the failed mark:\n%s", logs)
	}
}

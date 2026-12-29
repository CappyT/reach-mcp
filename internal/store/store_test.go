package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T, path string) *DB {
	t.Helper()
	d, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestOpenMigratesTwiceWithOwnerOnlyFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	first, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	d := open(t, path)

	var version int
	if err := d.db.QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 2 {
		t.Errorf("user_version = %d, want 2", version)
	}
	var mode string
	if err := d.db.QueryRowContext(t.Context(), "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var timeout int
	if err := d.db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", timeout)
	}

	// A write makes SQLite create the -wal and -shm files.
	if _, err := d.MarkDead(t.Context(), "reddit", "JDoe42", "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %o, want 600", filepath.Base(p), got)
		}
	}
}

func TestDeadFlag(t *testing.T) {
	d := open(t, filepath.Join(t.TempDir(), "reach.db"))
	ctx := t.Context()
	at := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)

	if since, err := d.DeadSince(ctx, "reddit", "JDoe42"); err != nil || !since.IsZero() {
		t.Fatalf("DeadSince before mark = %v, %v", since, err)
	}
	changed, err := d.MarkDead(ctx, "reddit", "JDoe42", "bad_credentials", at)
	if err != nil || !changed {
		t.Fatalf("first MarkDead = %v, %v; want a transition", changed, err)
	}
	changed, err = d.MarkDead(ctx, "reddit", "JDoe42", "bad_credentials", at.Add(time.Hour))
	if err != nil || changed {
		t.Fatalf("second MarkDead = %v, %v; want no transition", changed, err)
	}
	if since, err := d.DeadSince(ctx, "reddit", "JDoe42"); err != nil || !since.Equal(at) {
		t.Fatalf("DeadSince = %v, %v; want the first mark %v", since, err, at)
	}
	if since, _ := d.DeadSince(ctx, "reddit", "other"); !since.IsZero() {
		t.Errorf("another Account is dead since %v", since)
	}
	if err := d.ClearDead(ctx, "reddit", "jdoe42"); err != nil {
		t.Fatal(err)
	}
	if since, err := d.DeadSince(ctx, "reddit", "JDoe42"); err != nil || !since.IsZero() {
		t.Fatalf("DeadSince after clear = %v, %v", since, err)
	}
}

func TestOpenTightensAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	db, err = Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		fi, err := os.Stat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", filepath.Base(p), fi.Mode().Perm())
		}
	}
}

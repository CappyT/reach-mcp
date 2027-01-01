package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// A Pending write from before the column pin stays, with an empty pin.
func TestPendingWriteFromBeforeThePin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	d := open(t, path)
	now := time.Now()
	for _, stmt := range []string{
		"DROP TRIGGER pending_pictures_ended",
		"DROP TRIGGER pending_pictures_dropped",
		"DROP TABLE pending_pictures",
		"ALTER TABLE pending_writes DROP COLUMN pin",
		"PRAGMA user_version = 3",
		`INSERT INTO pending_writes (id, token_hash, client, tool, account, args, summary, status, expires_at)
			VALUES ('OLD', x'01', 'writer', 'reddit_post', 'main', '{}', 'post', 'pending', 32503680000)`,
	} {
		if _, err := d.db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()

	d = open(t, path)
	w, err := d.ClaimPendingWrite(t.Context(), []byte{1}, now)
	if err != nil || w.ID != "OLD" || w.Summary != "post" || w.Pin != "" {
		t.Errorf("old write = %+v, %v", w, err)
	}
}

func TestAnEndedWriteKeepsNoContent(t *testing.T) {
	d := open(t, filepath.Join(t.TempDir(), "reach.db"))
	now := time.Now()
	for id, end := range map[string]func() error{
		"finished": func() error { return d.FinishPendingWrite(t.Context(), "finished", WriteDone, "{}") },
		"stopped":  func() error { return d.FailRunningWrites(t.Context(), "stopped") },
	} {
		w := PendingWrite{ID: id, Client: "writer", Tool: "reddit_post", Account: "main", Args: id, Summary: "post", Pin: "target", ExpiresAt: now.Add(time.Hour)}
		if _, _, err := d.AddPendingWrite(t.Context(), w, []byte(id), now); err != nil {
			t.Fatal(err)
		}
		if got, err := d.ClaimPendingWrite(t.Context(), []byte(id), now); err != nil || got.Pin != "target" {
			t.Errorf("claimed %s = %+v, %v", id, got, err)
		}
		if err := end(); err != nil {
			t.Fatal(err)
		}
		if got, err := d.PendingWriteOf(t.Context(), "writer", id, now); err != nil || got.Args+got.Summary+got.Pin != "" {
			t.Errorf("%s = %+v, %v", id, got, err)
		}
	}
}

// addPictures stores a write with two pictures, and its id as its token hash.
func addPictures(t *testing.T, d *DB, id string, now, expires time.Time) {
	t.Helper()
	w := PendingWrite{ID: id, Client: "writer", Tool: "x_create_post", Account: "main", Args: id, JPEGs: [][]byte{[]byte("one"), []byte("two")}, ExpiresAt: expires}
	if got, _, err := d.AddPendingWrite(t.Context(), w, []byte(id), now); err != nil || got.Pictures != 2 {
		t.Fatalf("added %+v, %v", got, err)
	}
}

func wantPictures(t *testing.T, d *DB, id string, want int) {
	t.Helper()
	var got int
	if err := d.db.QueryRowContext(t.Context(), "SELECT count(*) FROM pending_pictures WHERE write_id = ?", id).Scan(&got); err != nil || got != want {
		t.Errorf("the database has %d pictures of %s, want %d (%v)", got, id, want, err)
	}
}

func TestThePicturesOfAWriteEndWithIt(t *testing.T) {
	now := time.Now()
	for name, end := range map[string]func(*DB) error{
		"done":     func(d *DB) error { return d.FinishPendingWrite(t.Context(), "A", WriteDone, "{}") },
		"failed":   func(d *DB) error { return d.FinishPendingWrite(t.Context(), "A", WriteFailed, "x") },
		"rejected": func(d *DB) error { return d.FinishPendingWrite(t.Context(), "A", WriteRejected, "") },
		"stopped":  func(d *DB) error { return d.FailRunningWrites(t.Context(), "x") },
		"dropped":  func(d *DB) error { return d.DropPendingWrite(t.Context(), "A") },
	} {
		t.Run(name, func(t *testing.T) {
			d := open(t, filepath.Join(t.TempDir(), "reach.db"))
			addPictures(t, d, "A", now, now.Add(time.Hour))
			addPictures(t, d, "B", now, now.Add(time.Hour))
			if w, err := d.ClaimPendingWrite(t.Context(), []byte("A"), now); err != nil || w.Pictures != 2 {
				t.Errorf("claimed %+v, %v", w, err)
			}
			if err := end(d); err != nil {
				t.Fatal(err)
			}
			wantPictures(t, d, "A", 0)
			wantPictures(t, d, "B", 2)
		})
	}
}

func TestPendingPictureNeedsTheTokenOfAWaitingWrite(t *testing.T) {
	d := open(t, filepath.Join(t.TempDir(), "reach.db"))
	now := time.Now()
	addPictures(t, d, "A", now, now.Add(time.Hour))
	for number, want := range map[int]string{1: "one", 2: "two"} {
		if got, err := d.PendingPicture(t.Context(), []byte("A"), number, now); err != nil || string(got) != want {
			t.Errorf("picture %d = %q, %v", number, got, err)
		}
	}
	refused := func(what, token string, number int, now time.Time) {
		t.Helper()
		if got, err := d.PendingPicture(t.Context(), []byte(token), number, now); !errors.Is(err, ErrNoWrite) {
			t.Errorf("%s = %q, %v", what, got, err)
		}
	}
	refused("another token", "B", 1, now)
	refused("another number", "A", 3, now)
	refused("an expired write", "A", 1, now.Add(time.Hour))
	if _, err := d.ClaimPendingWrite(t.Context(), []byte("A"), now); err != nil {
		t.Fatal(err)
	}
	refused("a running write", "A", 1, now)
}

func TestDropExpiredPictures(t *testing.T) {
	d := open(t, filepath.Join(t.TempDir(), "reach.db"))
	now := time.Unix(1_800_000_000, 0)
	addPictures(t, d, "A", now, now.Add(time.Hour))
	addPictures(t, d, "B", now, now.Add(2*time.Hour))
	for _, step := range []struct {
		after, next time.Duration
		a, b        int
	}{{0, time.Hour, 2, 2}, {time.Hour, 2 * time.Hour, 0, 2}, {2 * time.Hour, 0, 0, 0}} {
		next, err := d.DropExpiredPictures(t.Context(), now.Add(step.after))
		if want := now.Add(step.next); err != nil || step.next != 0 && !next.Equal(want) || step.next == 0 && !next.IsZero() {
			t.Errorf("after %v: next = %v, %v", step.after, next, err)
		}
		wantPictures(t, d, "A", step.a)
		wantPictures(t, d, "B", step.b)
	}
}

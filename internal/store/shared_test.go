package store

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	rstore "github.com/CappyT/go-reddit/store"
)

// childEnv holds the database path in a process that a test starts.
const childEnv = "REACH_TEST_SHARED_DB"

// TestSharedChild is the other process of the tests below.
func TestSharedChild(t *testing.T) {
	path := os.Getenv(childEnv)
	if path == "" {
		t.Skip("runs as a child process only")
	}
	d, err := OpenShared(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := d.Exclusive(ctx, "reddit", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func child(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSharedChild$")
	cmd.Env = append(os.Environ(), childEnv+"="+path)
	return cmd
}

func openShared(t *testing.T, path string) *DB {
	t.Helper()
	d, err := OpenShared(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestExclusiveKeepsAnotherProcessOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	d := openShared(t, path)
	if err := d.Exclusive(t.Context(), "reddit", func() error {
		if out, err := child(t, path).CombinedOutput(); err == nil {
			t.Errorf("the other process got the lock:\n%s", out)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if out, err := child(t, path).CombinedOutput(); err != nil {
		t.Errorf("the other process did not get the free lock: %v\n%s", err, out)
	}
}

func TestExclusiveGivesUpWithTheContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	first, second := openShared(t, path), openShared(t, path)
	for name, d := range map[string]*DB{"same handle": first, "another handle": second} {
		if err := first.Exclusive(t.Context(), "reddit", func() error {
			ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
			defer cancel()
			if err := d.Exclusive(ctx, "reddit", func() error { return nil }); !errors.Is(err, ErrBusy) {
				t.Errorf("%s: err = %v, want ErrBusy", name, err)
			}
			return d.Exclusive(t.Context(), "linkedin", func() error { return nil })
		}); err != nil {
			t.Fatal(err)
		}
		if err := d.Exclusive(t.Context(), "reddit", func() error { return nil }); err != nil {
			t.Errorf("%s: after the release: %v", name, err)
		}
	}
}

func TestProcessesOpenANewDatabaseTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "with space #1%", "reach.db")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	cmds := make([]*exec.Cmd, 6)
	for i := range cmds {
		cmds[i] = child(t, path)
		cmds[i].Stdout, cmds[i].Stderr = os.Stderr, os.Stderr
		if err := cmds[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Errorf("open of a new database: %v", err)
		}
	}
}

func TestChangedSeesTheSaveOfAnotherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	a := NewPlatformState[rstore.State](openShared(t, path), "reddit")
	b := NewPlatformState[rstore.State](openShared(t, path), "reddit")
	want := func(step string, p *PlatformState[rstore.State], changed bool) {
		t.Helper()
		if got, err := p.Changed(t.Context()); err != nil || got != changed {
			t.Errorf("%s: Changed = %v, %v; want %v", step, got, err, changed)
		}
	}
	want("empty", a, false)
	if err := a.Save(t.Context(), &rstore.State{AnonLoid: "one"}); err != nil {
		t.Fatal(err)
	}
	want("own save", a, false)
	want("save of a", b, true)
	if _, err := b.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	want("after the load", b, false)
}

func TestHoldsAreSharedOnlyInASharedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	until := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	d := openShared(t, path)
	for _, u := range []time.Time{until, until.Add(-time.Minute)} {
		if err := d.Holds("reddit").SaveHold(t.Context(), "JDoe42", u); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := openShared(t, path).Holds("reddit").HoldUntil(t.Context(), "JDoe42"); err != nil || !got.Equal(until) {
		t.Errorf("hold = %v, %v; want the later end %v", got, err, until)
	}
	if got, err := open(t, path).Holds("reddit").HoldUntil(t.Context(), "JDoe42"); err != nil || !got.IsZero() {
		t.Errorf("hold in a database of one process = %v, %v; want none", got, err)
	}
}

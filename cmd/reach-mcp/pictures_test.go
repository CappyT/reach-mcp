package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/CappyT/reach-mcp/internal/store"
)

// A config without approvals has to delete the pictures of an earlier one too.
func TestServeDeletesExpiredPicturesAtTheStart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "reach.db")
	db, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	if _, _, err := db.AddPendingWrite(t.Context(), store.PendingWrite{
		ID: "OLD", Client: "writer", Tool: "x_create_post", JPEGs: [][]byte{[]byte("jpeg")}, ExpiresAt: now.Add(-time.Second),
	}, []byte("hash"), now); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	o := serveOptions{Config: serveConfig(t, dir, serveSetup{}), DB: path, AdminSocket: filepath.Join(dir, "admin.sock"), Listen: "127.0.0.1:0"}
	go func() {
		done <- runServe(ctx, o, serveDeps{logOut: &syncBuffer{}, ready: func(string) {}})
	}()
	pictures := 1
	for deadline := now.Add(10 * time.Second); pictures > 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		w, err := db.PendingWriteOf(t.Context(), "writer", "OLD", now)
		if err != nil {
			t.Fatal(err)
		}
		pictures = w.Pictures
	}
	cancel()
	if err := <-done; err != nil || pictures != 0 {
		t.Errorf("serve = %v with %d pictures left, want none", err, pictures)
	}
}

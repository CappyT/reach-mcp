package main

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/CappyT/go-telegram/telegramtest"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

var (
	// telegramTools are the Telegram tools of the read Toolset.
	telegramTools = []string{"telegram_get_channel", "telegram_get_channel_stats", "telegram_get_post_stats", "telegram_search"}
	// telegramChatTools are the reads of the dm Toolset.
	telegramChatTools = []string{
		"telegram_get_chat", "telegram_get_message", "telegram_get_messages", "telegram_list_chats",
		"telegram_list_members", "telegram_list_topics", "telegram_search_messages",
	}
)

// telegramLine returns the exported line of a logged-in account of srv.
func telegramLine(t *testing.T, srv *telegramtest.Server) string {
	t.Helper()
	client, err := gotelegram.New(gotelegram.WithInvoker(srv), gotelegram.WithStore(srv.Store("main")))
	if err != nil {
		t.Fatal(err)
	}
	line, err := client.Export(t.Context(), "main")
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func TestServeWithTelegram(t *testing.T) {
	srv := telegramtest.NewServer()
	h := startServeWith(t, serveSetup{accounts: "[telegram/main]", telegram: telegramOptions(srv)})
	cs := h.connect(t)
	if got := allToolNames(t, cs); !slices.Equal(got, telegramTools) {
		t.Errorf("tools/list = %v, want %v", got, telegramTools)
	}
	search := map[string]any{"query": "channel"}
	if text, _ := callText(t, cs, "telegram_search", search); !strings.HasPrefix(text, "needs_import: ") || !strings.Contains(text, "account login telegram") {
		t.Errorf("telegram_search before an import = %s", text)
	}

	line := telegramLine(t, srv)
	o := accountImportOptions{Platform: "telegram", Account: "main", AdminSocket: h.socket}
	var out strings.Builder
	if err := runAccountImport(t.Context(), o, strings.NewReader(line+"\n"), &out); err != nil || strings.TrimSpace(out.String()) != "main" {
		t.Fatalf("account import = %q, %v", out.String(), err)
	}
	if text, failed := callText(t, cs, "telegram_search", search); failed {
		t.Errorf("telegram_search = %s", text)
	}
	if err := runAccountImport(t.Context(), o, strings.NewReader("sessionid=fake"), io.Discard); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Errorf("import of a cookie = %v, want HTTP 400", err)
	}
	if strings.Contains(h.logs.String(), line) {
		t.Error("the logs hold the session")
	}
}

func TestServeWithoutATelegramGrantListsNoTelegramTool(t *testing.T) {
	for _, name := range allToolNames(t, startServe(t).connect(t)) {
		if strings.HasPrefix(name, "telegram_") {
			t.Errorf("tools/list holds %s", name)
		}
	}
}

func TestTwoLocalServersShareATelegramAccount(t *testing.T) {
	dir := t.TempDir()
	srv := telegramtest.NewServer()
	deps := serveDeps{telegramOpts: telegramOptions(srv)}
	localImport(t, dir, "telegram", "main", telegramLine(t, srv), deps)
	first, second := startLocal(t, localOptions{Dir: dir}, deps), startLocal(t, localOptions{Dir: dir}, deps)
	want := slices.Sorted(slices.Values(slices.Concat(anonymousTools, telegramTools, telegramChatTools)))
	if got := allToolNames(t, first); !slices.Equal(got, want) {
		t.Errorf("tools/list = %v, want %v", got, want)
	}
	var wg sync.WaitGroup
	for range 3 {
		for _, cs := range []*mcp.ClientSession{first, second} {
			wg.Go(func() {
				if text, failed := callText(t, cs, "telegram_list_chats", nil); failed {
					t.Errorf("telegram_list_chats = %s", text)
				}
			})
		}
	}
	wg.Wait()
}

// connectedAdmin is a Platform that keeps a connection open.
type connectedAdmin struct {
	server.AccountAdmin
	did func(step string)
}

func (a connectedAdmin) Reload(context.Context) error { a.did("reload"); return nil }
func (a connectedAdmin) Release()                     { a.did("release") }

func TestGuardReleasesTheConnectionBeforeTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	var dbs [2]*store.DB
	for i := range dbs {
		db, err := store.OpenShared(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		dbs[i] = db
	}
	var steps []string
	l := &local{platforms: &platforms{admins: map[string]server.AccountAdmin{"telegram": connectedAdmin{did: func(step string) {
		steps = append(steps, step)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if err := dbs[1].Exclusive(ctx, "telegram", func() error { return nil }); err == nil {
			t.Errorf("another process got the lock during %s", step)
		}
	}}}}, db: dbs[0]}
	failure := errors.New("fake failure")
	if err := l.guard(t.Context(), "telegram", func() error {
		steps = append(steps, "call")
		return failure
	}); !errors.Is(err, failure) {
		t.Errorf("guard = %v", err)
	}
	if want := []string{"reload", "call", "release"}; !slices.Equal(steps, want) {
		t.Errorf("steps = %v, want %v", steps, want)
	}
	if err := dbs[1].Exclusive(t.Context(), "telegram", func() error { return nil }); err != nil {
		t.Errorf("the lock after guard = %v", err)
	}
}

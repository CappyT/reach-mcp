package telegram

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	gotelegram "github.com/CappyT/go-telegram"
	"github.com/CappyT/go-telegram/telegramtest"
	"github.com/gotd/td/bin"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/server/servertest"
	"github.com/CappyT/reach-mcp/internal/store"
)

const testAccount = "main"

var (
	friend  = strconv.Itoa(telegramtest.FriendID)
	group   = strconv.Itoa(telegramtest.GroupID)
	talk    = strconv.Itoa(telegramtest.DiscussionID)
	forum   = strconv.Itoa(telegramtest.ForumID)
	channel = strconv.Itoa(telegramtest.ChannelID)
)

// fakeTelegram is the telegramtest.Server of one process. before, when not nil,
// runs before each request.
type fakeTelegram struct {
	*telegramtest.Server
	before func()
}

func (f *fakeTelegram) Invoke(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
	if f.before != nil {
		f.before()
	}
	return f.Server.Invoke(ctx, in, out)
}

// sentBy returns the requests that fn sends.
func (f *fakeTelegram) sentBy(fn func()) []string {
	before := len(f.Calls())
	fn()
	return f.Calls()[before:]
}

// fakeClock moves only when a test or a budget wait moves it.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.Advance(d)
	return nil
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type harness struct {
	fake  *fakeTelegram
	clock *fakeClock
	path  string
	logs  *bytes.Buffer
	s     *Sessions
	a     *Adapter
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		fake:  &fakeTelegram{Server: telegramtest.NewServer()},
		clock: &fakeClock{now: time.Date(2026, 12, 29, 10, 3, 0, 0, time.UTC)},
		path:  filepath.Join(t.TempDir(), "reach.db"),
		logs:  &bytes.Buffer{},
	}
	h.start(t, store.Open)
	return h
}

// start opens the database and builds the adapter on it, as a new process does.
func (h *harness) start(t *testing.T, open func(context.Context, string) (*store.DB, error)) *store.DB {
	t.Helper()
	db, err := open(t.Context(), h.path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	h.s, err = NewSessions(db, config.DefaultLimits, logger, redactor.Add, h.clock, gotelegram.WithInvoker(h.fake), gotelegram.WithPace(0, 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.s.Close)
	h.a = NewAdapter(h.s, config.DefaultLimits, logger)
	return db
}

// exported returns the line of a logged-in account of the fake Telegram.
func exported(t *testing.T) string {
	t.Helper()
	srv := telegramtest.NewServer()
	client, err := gotelegram.New(gotelegram.WithInvoker(srv), gotelegram.WithStore(srv.Store(testAccount)))
	if err != nil {
		t.Fatal(err)
	}
	line, err := client.Export(t.Context(), testAccount)
	if err != nil {
		t.Fatal(err)
	}
	return line
}

// imported stores testAccount, lets it see its chats and gives its throttle
// bucket back the tokens.
func (h *harness) imported(t *testing.T) {
	t.Helper()
	if _, err := h.s.ImportAccount(t.Context(), testAccount, exported(t)); err != nil {
		t.Fatal(err)
	}
	if err := h.run(t, "Chats", func(ctx context.Context, sess *gotelegram.Session) error {
		_, err := sess.Chats(ctx, gotelegram.ChatsOptions{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	h.clock.Advance(time.Minute)
}

// run runs one go-telegram call as a tool call does, and returns the error of
// the tool.
func (h *harness) run(t *testing.T, op string, fn func(context.Context, *gotelegram.Session) error) error {
	t.Helper()
	c := &call{a: h.a, account: testAccount}
	return server.ToolError(t.Context(), h.a.logger, platform, testAccount, c.do(t.Context(), op, fn), h.a.mapError)
}

// me is the cheapest call.
func (h *harness) me(t *testing.T) error {
	t.Helper()
	return h.run(t, "Me", func(ctx context.Context, sess *gotelegram.Session) error {
		_, err := sess.Me(ctx)
		return err
	})
}

func (h *harness) dead(t *testing.T) bool {
	t.Helper()
	since, err := h.s.status.DeadSince(t.Context(), testAccount)
	if err != nil {
		t.Fatal(err)
	}
	return !since.IsZero()
}

// exec runs a statement on the database file through a second connection.
func (h *harness) exec(t *testing.T, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+h.path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), stmt); err != nil {
		t.Fatal(err)
	}
}

// toolHarness serves the tools of toolsets, or all of them, as testAccount to a
// Client whose Owner accepts every write.
func toolHarness(t *testing.T, toolsets ...string) (*harness, *servertest.Session) {
	t.Helper()
	h := newHarness(t)
	h.imported(t)
	all := h.a.Tools()
	if len(toolsets) > 0 {
		all = slices.DeleteFunc(all, func(tool server.Tool) bool { return !slices.Contains(toolsets, tool.Toolset) })
	}
	return h, servertest.New(t, config.AccountRef{Platform: platform, Name: testAccount}, all)
}

// wantJSON fails the test unless the result of the tool name is want.
func wantJSON(t *testing.T, s *servertest.Session, name string, args map[string]any, want string) {
	t.Helper()
	var got, wanted any
	s.Read(t, name, args, &got)
	if err := json.Unmarshal([]byte(want), &wanted); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wanted) {
		text, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("%s = %s\nwant %s", name, text, want)
	}
}

func wantError(t *testing.T, err error, prefix string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("err = %v, want %q", err, prefix)
	}
}

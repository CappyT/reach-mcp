package main

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/platform/reddit/reddittest"
	"github.com/CappyT/reach-mcp/internal/server"
)

var (
	amazonTools = []string{"amazon_get_product", "amazon_search"}
	// youtubeTools are the public YouTube tools.
	youtubeTools = []string{
		"youtube_get_channel", "youtube_get_channel_videos", "youtube_get_comments", "youtube_get_playlist",
		"youtube_get_transcript", "youtube_get_video", "youtube_search",
	}
	// anonymousTools are the tools that need no account.
	anonymousTools = slices.Concat(amazonTools, youtubeTools)
)

// startLocal runs one local server on dir, as an MCP client starts it.
func startLocal(t *testing.T, o localOptions, deps serveDeps) *mcp.ClientSession {
	t.Helper()
	if deps.logOut == nil {
		deps.logOut = io.Discard
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := runLocal(context.Background(), o, inR, outW, deps)
		outW.CloseWithError(err)
		done <- err
	}()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e"}, nil).Connect(t.Context(), &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		cs.Close()
		if err := <-done; err != nil {
			t.Errorf("local = %v after its input ended, want a clean stop", err)
		}
	})
	return cs
}

func allToolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// callText calls a tool and returns its text and whether it failed.
func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return "", true
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func localImport(t *testing.T, dir, platform, account, cookie string, deps serveDeps) {
	t.Helper()
	deps.logOut = io.Discard
	o := accountImportOptions{Platform: platform, Account: account, Local: true, Dir: dir}
	if err := runLocalImport(t.Context(), o, strings.NewReader(cookie), io.Discard, deps); err != nil {
		t.Fatalf("import %s/%s: %v", platform, account, err)
	}
}

func TestLocalWithoutAnySetupServesTheAnonymousTools(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "reach-mcp")
	if got := allToolNames(t, startLocal(t, localOptions{Dir: dir}, serveDeps{})); !slices.Equal(got, anonymousTools) {
		t.Errorf("tools/list = %v, want %v", got, anonymousTools)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err == nil && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v, want owner only", path, fi.Mode())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLocalServesTheReadToolsOfImportedAccounts(t *testing.T) {
	dir := t.TempDir()
	fake := reddittest.New(t)
	deps := serveDeps{redditOpts: fake.Options()}
	fake.SetCookieUser("cookie-a", "JDoe42")
	fake.SetCookieUser("cookie-b", "Other")
	localImport(t, dir, "reddit", "jdoe42", "cookie-a", deps)

	var out strings.Builder
	deps.logOut = io.Discard
	if err := runLocalList(t.Context(), accountListOptions{Local: true, Dir: dir}, &out, deps); err != nil {
		t.Fatal(err)
	}
	var got []server.Account
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil || len(got) != 2 || got[0].Platform != "reddit" || got[0].Name != "JDoe42" || got[1] != (server.Account{Platform: "youtube", Name: "anonymous"}) {
		t.Fatalf("list = %s, %v", out.String(), err)
	}

	want := slices.Sorted(slices.Values(slices.Concat(anonymousTools, readTools, []string{"reddit_get_messages", "reddit_list_conversations"})))
	if got := allToolNames(t, startLocal(t, localOptions{Dir: dir}, deps)); !slices.Equal(got, want) {
		t.Errorf("tools/list = %v, want %v", got, want)
	}

	localImport(t, dir, "reddit", "Other", "cookie-b", deps)
	text, failed := callText(t, startLocal(t, localOptions{Dir: dir}, deps), "reddit_list_subscriptions", nil)
	if !failed || !strings.HasPrefix(text, "invalid_argument: account is required") || !strings.Contains(text, "JDoe42, Other") {
		t.Errorf("call without an account = %q, want the two names", text)
	}
}

func TestLocalReadsTheMailSectionOfAConfig(t *testing.T) {
	dir := t.TempDir()
	const text = `
mail:
  session_url: https://mail.example.com/jmap/session
  accounts:
    - {name: agents, address: agents@example.test, api_key_env: MAIL_API_KEY, masked_quota: 50}
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := serveDeps{getenv: func(string) string { return "fake-api-key" }}
	want := slices.Concat(amazonTools, []string{"mail_get_messages", "mail_search"}, youtubeTools)
	if got := allToolNames(t, startLocal(t, localOptions{Dir: dir}, deps)); !slices.Equal(got, want) {
		t.Errorf("tools/list = %v, want %v", got, want)
	}
}

func TestLocalRefusesAMissingExplicitConfig(t *testing.T) {
	o := localOptions{Dir: t.TempDir(), Config: filepath.Join(t.TempDir(), "nope.yaml")}
	if err := runLocal(t.Context(), o, strings.NewReader(""), io.Discard, serveDeps{logOut: io.Discard}); err == nil {
		t.Error("a missing --config file was ignored")
	}
}

func TestLocalPicksUpACookieImportedWhileItRuns(t *testing.T) {
	dir := t.TempDir()
	fake := reddittest.New(t)
	fake.SetTokenTTL(30 * time.Minute) // inside the refresh window: every call mints
	deps := serveDeps{redditOpts: fake.Options()}
	fake.SetCookieUser("cookie-old", "JDoe42")
	localImport(t, dir, "reddit", "JDoe42", "cookie-old", deps)
	cs := startLocal(t, localOptions{Dir: dir}, deps)

	fake.SetCookieUser("cookie-new", "JDoe42")
	localImport(t, dir, "reddit", "JDoe42", "cookie-new", deps)
	fake.SetCookieUser("cookie-old", "") // Reddit rejects it from now on
	mints := fake.Mints()
	// The fake has no answer for this operation: only the session matters.
	text, _ := callText(t, cs, "reddit_list_subscriptions", nil)
	if strings.HasPrefix(text, "needs_import") || fake.Mints() == mints || fake.LastCookie() != "cookie-new" {
		t.Errorf("after a new import the running server answers %q, last cookie %q", text, fake.LastCookie())
	}
}

// strictInstagram accepts only the csrftoken of its last answer, and rotates
// it in every answer.
type strictInstagram struct {
	// during, when not nil, runs while a request is in progress.
	during  func()
	mu      sync.Mutex
	csrf    string
	n       int
	refused int
	limited bool
}

var csrfCookie = regexp.MustCompile(`csrftoken=([^;]+)`)

func (f *strictInstagram) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	if f.during != nil {
		f.during()
	}
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	if f.limited {
		return answer(http.StatusTooManyRequests, `{"message":"Please wait a few minutes before you try again.","status":"fail"}`)
	}
	m := csrfCookie.FindStringSubmatch(r.Header.Get("Cookie"))
	if m == nil || (f.csrf != "" && m[1] != f.csrf) {
		f.refused++
		return answer(http.StatusForbidden, `{"message":"login_required","status":"fail"}`)
	}
	file := map[string]string{"/api/v1/accounts/current_user/": "current_user.json", "/api/v1/users/9001/info/": "profile.json"}[r.URL.Path]
	body, err := os.ReadFile(filepath.Join("..", "..", "internal", "platform", "instagram", "testdata", file))
	if err != nil {
		return nil, err
	}
	res, err := answer(http.StatusOK, string(body))
	f.csrf = "rotated-csrf-" + strings.Repeat("x", f.n)
	res.Header.Set("Set-Cookie", "csrftoken="+f.csrf+"; Path=/; Secure")
	if err := r.Context().Err(); err != nil {
		return nil, err // the answer is lost, and its new cookie with it
	}
	return res, err
}

const instagramLine = "sessionid=9001%3Afakesessionvalue; csrftoken=fakecsrftokenvalue"

func TestTwoLocalServersShareRotatedCookies(t *testing.T) {
	dir := t.TempDir()
	fake := &strictInstagram{}
	deps := serveDeps{instagramOpts: []goinstagram.Option{goinstagram.WithHTTPClient(&http.Client{Transport: fake})}}
	localImport(t, dir, "instagram", "brand", instagramLine, deps)

	first, second := startLocal(t, localOptions{Dir: dir}, deps), startLocal(t, localOptions{Dir: dir}, deps)
	var wg sync.WaitGroup
	for range 4 {
		for _, cs := range []*mcp.ClientSession{first, second} {
			wg.Go(func() {
				if text, failed := callText(t, cs, "instagram_get_profile", nil); failed {
					t.Errorf("instagram_get_profile = %s", text)
				}
			})
		}
	}
	wg.Wait()
	if fake.refused != 0 {
		t.Errorf("%d requests carried an old cookie", fake.refused)
	}
}

func TestLocalSavesTheCookieOfAnAbandonedCall(t *testing.T) {
	const profileCall = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"e2e","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"instagram_get_profile","arguments":{}}}
`
	for _, how := range []string{"input ends", "signal", "cancelled by the user"} {
		t.Run(how, func(t *testing.T) {
			dir := t.TempDir()
			fake := &strictInstagram{}
			deps := serveDeps{logOut: io.Discard, instagramOpts: []goinstagram.Option{goinstagram.WithHTTPClient(&http.Client{Transport: fake})}}
			localImport(t, dir, "instagram", "brand", instagramLine, deps)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			in, w := io.Pipe()
			fake.during = func() {
				switch how {
				case "signal":
					cancel()
				case "cancelled by the user":
					io.WriteString(w, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":2}}`+"\n")
				}
				w.Close()
				time.Sleep(50 * time.Millisecond) // the server sees the end first
			}
			go io.WriteString(w, profileCall)
			if err := runLocal(ctx, localOptions{Dir: dir}, in, io.Discard, deps); err != nil {
				t.Errorf("local = %v, want a clean stop", err)
			}
			if fake.n != 2 {
				t.Fatalf("requests = %d, want the import and the call", fake.n)
			}
			fake.during = nil
			if text, failed := callText(t, startLocal(t, localOptions{Dir: dir}, deps), "instagram_get_profile", nil); failed {
				t.Errorf("the next server = %s", text)
			}
		})
	}
}

func TestTwoLocalServersShareAHold(t *testing.T) {
	dir := t.TempDir()
	fake := &strictInstagram{}
	deps := serveDeps{instagramOpts: []goinstagram.Option{goinstagram.WithHTTPClient(&http.Client{Transport: fake})}}
	localImport(t, dir, "instagram", "brand", instagramLine, deps)
	first, second := startLocal(t, localOptions{Dir: dir}, deps), startLocal(t, localOptions{Dir: dir}, deps)

	fake.limited = true
	if text, _ := callText(t, first, "instagram_get_profile", nil); !strings.HasPrefix(text, "rate_limited") {
		t.Fatalf("first server = %q", text)
	}
	sent := fake.n
	if text, _ := callText(t, second, "instagram_get_profile", nil); !strings.HasPrefix(text, "rate_limited") {
		t.Errorf("second server = %q, want the hold of the first", text)
	}
	if fake.n != sent {
		t.Error("the second server sent a request during the hold")
	}
}

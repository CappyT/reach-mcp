package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stubAdmin struct {
	accounts []Account
	err      error
	cookie   string
}

func (s *stubAdmin) ImportAccount(_ context.Context, name, cookie string) (string, error) {
	s.cookie = cookie
	return name, s.err
}

func (s *stubAdmin) ListAccounts(context.Context) ([]Account, error) { return s.accounts, s.err }

func call(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body)))
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestAdminImport(t *testing.T) {
	tests := map[string]struct {
		path, body string
		err        error
		status     int
		answer     string
	}{
		"ok":               {"/accounts/reddit/JDoe42", " c \n", nil, 200, `{"account":"JDoe42"}`},
		"conflict":         {"/accounts/reddit/JDoe42", "c", &AdminError{Status: 409, Msg: "names both"}, 409, `{"error":"names both"}`},
		"server fault":     {"/accounts/reddit/JDoe42", "c", errors.New("internal: x"), 500, `{"error":"internal: x"}`},
		"empty cookie":     {"/accounts/reddit/JDoe42", " \n", nil, 400, `{"error":"the cookie is empty"}`},
		"unknown platform": {"/accounts/linkedin/JDoe42", "c", nil, 404, `{"error":"unknown platform \"linkedin\""}`},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			stub := &stubAdmin{err: tc.err}
			h := NewAdminHandler(map[string]AccountAdmin{"reddit": stub}, slog.New(slog.DiscardHandler))
			status, answer := call(t, h, http.MethodPost, tc.path, tc.body)
			if status != tc.status || answer != tc.answer {
				t.Errorf("answer = %d %s, want %d %s", status, answer, tc.status, tc.answer)
			}
			if tc.status == 200 && stub.cookie != "c" {
				t.Errorf("cookie passed as %q, want it trimmed", stub.cookie)
			}
		})
	}
}

func TestAdminList(t *testing.T) {
	dead := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	stub := &stubAdmin{accounts: []Account{
		{Platform: "reddit", Name: "JDoe42"},
		{Platform: "reddit", Name: "Other", DeadSince: &dead},
	}}
	h := NewAdminHandler(map[string]AccountAdmin{"reddit": stub}, slog.New(slog.DiscardHandler))
	status, answer := call(t, h, http.MethodGet, "/accounts", "")
	want := `[{"platform":"reddit","name":"JDoe42","dead_since":null,"save_failed_at":null},` +
		`{"platform":"reddit","name":"Other","dead_since":"2026-11-11T10:00:00Z","save_failed_at":null}]`
	if status != 200 || answer != want {
		t.Errorf("answer = %d %s, want 200 %s", status, answer, want)
	}

	empty := NewAdminHandler(map[string]AccountAdmin{"reddit": &stubAdmin{}}, slog.New(slog.DiscardHandler))
	if _, answer := call(t, empty, http.MethodGet, "/accounts", ""); answer != "[]" {
		t.Errorf("empty list = %s, want []", answer)
	}
}

func TestListenAdminRefusesAFileThatIsNotASocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reach.db")
	if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ln, err := ListenAdmin(path); err == nil {
		ln.Close()
		t.Fatal("ListenAdmin replaced a regular file")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "data" {
		t.Fatalf("the file was changed: %q, %v", b, err)
	}
}

func TestListenAdminReplacesStaleSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.sock")
	stale, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	stale.Close() // leaves the socket file behind, as a killed process does
	ln, err := ListenAdmin(path)
	if err != nil {
		t.Fatalf("ListenAdmin over a stale file: %v", err)
	}
	defer ln.Close()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
		t.Errorf("socket mode = %v, want a 0600 socket", info.Mode())
	}

	srv := &http.Server{Handler: NewAdminHandler(map[string]AccountAdmin{"reddit": &stubAdmin{}}, slog.New(slog.DiscardHandler))}
	go srv.Serve(ln)
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
	resp, err := client.Get("http://admin/accounts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Errorf("GET over the socket = %d %s", resp.StatusCode, body)
	}
}

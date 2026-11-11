package access

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

func digest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// serve runs a bearer-protected handler for clients and returns the URL and
// a pointer to the Client name the handler saw last.
func serve(t *testing.T, clients []config.Client) (string, *string) {
	t.Helper()
	v, err := NewVerifier(clients)
	if err != nil {
		t.Fatal(err)
	}
	seen := new(string)
	h := auth.RequireBearerToken(v, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = auth.TokenInfoFromContext(r.Context()).UserID
	}))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL, seen
}

func get(t *testing.T, url, authz string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if authz != "" {
		req.Header.Set("Authorization", authz)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestVerifierValidToken(t *testing.T) {
	url, seen := serve(t, []config.Client{
		{Name: "claude-code", TokenSHA256: digest("cc-token")},
		{Name: "watcher", TokenSHA256: digest("watcher-token")},
	})
	if code := get(t, url, "Bearer watcher-token"); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if *seen != "watcher" {
		t.Errorf("handler ran as %q, want watcher", *seen)
	}
}

func TestVerifierRefuses(t *testing.T) {
	// opencode was removed from the config, so its old token is unknown.
	url, seen := serve(t, []config.Client{{Name: "claude-code", TokenSHA256: digest("cc-token")}})
	for name, authz := range map[string]string{
		"missing header":  "",
		"unknown token":   "Bearer nope",
		"removed client":  "Bearer opencode-token",
		"digest as token": "Bearer " + digest("cc-token"),
	} {
		t.Run(name, func(t *testing.T) {
			if code := get(t, url, authz); code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", code)
			}
			if *seen != "" {
				t.Errorf("handler ran as %q", *seen)
			}
		})
	}
}

func TestVerifierRejectsBadDigest(t *testing.T) {
	if _, err := NewVerifier([]config.Client{{Name: "a", TokenSHA256: "abcd"}}); err == nil {
		t.Fatal("no error for a short digest")
	}
}

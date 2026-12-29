package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
)

// maxCookieBytes bounds an import body. A session cookie is well under 4 KiB.
const maxCookieBytes = 64 << 10

// Account is one stored Account as the admin socket lists it.
type Account struct {
	Platform     string     `json:"platform"`
	Name         string     `json:"name"`
	DeadSince    *time.Time `json:"dead_since"`
	SaveFailedAt *time.Time `json:"save_failed_at"`
}

// AccountAdmin imports and lists the Accounts of one Platform.
type AccountAdmin interface {
	// ImportAccount stores a session cookie under name and returns the
	// Account name as the Platform spells it. An *AdminError sets the HTTP
	// status of the answer; any other error answers 500.
	ImportAccount(ctx context.Context, name, cookie string) (string, error)
	// ListAccounts returns the stored Accounts.
	ListAccounts(ctx context.Context) ([]Account, error)
}

// AdminError is an admin request that failed with a client-side cause.
type AdminError struct {
	Status int
	Msg    string
}

func (e *AdminError) Error() string { return e.Msg }

// NewAdminHandler serves the admin protocol for the given Platforms, keyed by
// Platform name.
func NewAdminHandler(platforms map[string]AccountAdmin, logger *slog.Logger) http.Handler {
	a := &admin{platforms: platforms, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /accounts/{platform}/{name}", a.importAccount)
	mux.HandleFunc("GET /accounts", a.listAccounts)
	return mux
}

// ListenAdmin listens on the admin Unix socket at path with mode 0600. It
// removes a stale socket file left by a previous process, and refuses a path
// that holds anything else, so a wrong flag cannot delete the database.
func ListenAdmin(path string) (net.Listener, error) {
	switch fi, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("admin socket: %w", err)
	case fi.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("admin socket: %s exists and is not a socket", path)
	default:
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("admin socket: remove stale %s: %w", path, err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("admin socket: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("admin socket: chmod %s: %w", path, err)
	}
	return ln, nil
}

type admin struct {
	platforms map[string]AccountAdmin
	logger    *slog.Logger
}

func (a *admin) importAccount(w http.ResponseWriter, r *http.Request) {
	platform, name := r.PathValue("platform"), r.PathValue("name")
	p, ok := a.platforms[platform]
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("unknown platform %q", platform))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCookieBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read cookie: "+err.Error())
		return
	}
	cookie := strings.TrimSpace(string(body))
	if cookie == "" {
		writeError(w, http.StatusBadRequest, "the cookie is empty")
		return
	}
	stored, err := p.ImportAccount(r.Context(), name, cookie)
	if err != nil {
		status := http.StatusInternalServerError
		if ae, ok := errors.AsType[*AdminError](err); ok {
			status = ae.Status
		}
		a.logger.LogAttrs(r.Context(), slog.LevelError, "account import failed",
			slog.String("platform", platform), slog.String("account", name),
			slog.Int("status", status), slog.String("error", err.Error()))
		writeError(w, status, err.Error())
		return
	}
	a.logger.LogAttrs(r.Context(), slog.LevelInfo, "account imported",
		slog.String("platform", platform), slog.String("account", stored))
	writeJSON(w, http.StatusOK, map[string]string{"account": stored})
}

func (a *admin) listAccounts(w http.ResponseWriter, r *http.Request) {
	out, platform, err := ListAccounts(r.Context(), a.platforms)
	if err != nil {
		a.logger.LogAttrs(r.Context(), slog.LevelError, "account list failed",
			slog.String("platform", platform), slog.String("error", err.Error()))
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ListAccounts returns the Accounts of all platforms, sorted by Platform. On
// an error it also returns the Platform that failed.
func ListAccounts(ctx context.Context, platforms map[string]AccountAdmin) ([]Account, string, error) {
	out := []Account{}
	for _, platform := range slices.Sorted(maps.Keys(platforms)) {
		accounts, err := platforms[platform].ListAccounts(ctx)
		if err != nil {
			return nil, platform, err
		}
		out = append(out, accounts...)
	}
	return out, "", nil
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

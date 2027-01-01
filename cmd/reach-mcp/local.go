package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
	"github.com/CappyT/reach-mcp/internal/tools"
)

// lockWait is how long a call waits for the other calls on its Platform.
const lockWait = time.Minute

// codeServerClosing is the go-sdk error of a client that left during a call.
const codeServerClosing = -32004

// local is the store of one user on their own computer, with the Platforms on
// it. Several processes can use the store at once.
type local struct {
	*platforms
	db *store.DB
}

func (l *local) close() {
	l.platforms.close()
	l.db.Close()
}

// runLocal serves MCP on in and out until in ends or ctx is done.
func runLocal(ctx context.Context, o localOptions, in io.Reader, out io.Writer, deps serveDeps) error {
	dir, err := localDir(o.Dir)
	if err != nil {
		return err
	}
	cfg, err := loadConfig(cmp.Or(o.Config, filepath.Join(dir, "config.yaml")))
	if o.Config == "" && errors.Is(err, fs.ErrNotExist) {
		cfg, err = &config.Config{Limits: config.DefaultLimits}, nil
	}
	if err != nil {
		return err
	}
	if cfg.Amazon == nil {
		cfg.Amazon = &config.Amazon{Accounts: []config.AmazonAccount{{Name: "it", Marketplace: "IT"}}}
	}
	l, err := openLocal(ctx, dir, cfg, o.LogLevel, deps)
	if err != nil {
		return err
	}
	defer l.close()

	accounts, _, err := server.ListAccounts(ctx, l.admins)
	if err != nil {
		return err
	}
	refs := make([]config.AccountRef, len(accounts))
	for i, a := range accounts {
		refs[i] = config.AccountRef{Platform: a.Platform, Name: a.Name}
	}
	srv, err := server.NewLocalServer(refs, l.tools, o.Write, func(ctx context.Context, platform string, call func(context.Context) error) error {
		return l.guard(ctx, platform, func() error {
			// When the user cancels a call, its request must not stop halfway:
			// that loses the cookie that the answer rotates. The call still
			// ends at its own deadline.
			return call(context.WithoutCancel(ctx))
		})
	})
	if err != nil {
		return err
	}
	// Run waits for the calls in progress before it returns.
	err = srv.Run(ctx, &mcp.IOTransport{Reader: io.NopCloser(in), Writer: nopWriteCloser{out}})
	closing, ok := errors.AsType[*jsonrpc.Error](err)
	if ctx.Err() != nil || ok && closing.Code == codeServerClosing {
		return nil
	}
	return err
}

func runLocalImport(ctx context.Context, o accountImportOptions, in io.Reader, out io.Writer, deps serveDeps) error {
	cookie, err := readCookie(o.CookieFile, in)
	if err != nil {
		return err
	}
	l, err := openLocalAccounts(ctx, o.Dir, deps)
	if err != nil {
		return fmt.Errorf("account import: %w", err)
	}
	defer l.close()
	stored, err := l.importAccount(ctx, o.Platform, o.Account, cookie)
	if err != nil {
		return fmt.Errorf("account import: %w", err)
	}
	_, err = fmt.Fprintln(out, stored)
	return err
}

func (l *local) importAccount(ctx context.Context, platform, account, cookie string) (stored string, err error) {
	admin, ok := l.admins[platform]
	if !ok {
		return "", fmt.Errorf("platform %q takes no cookie", platform)
	}
	err = l.guard(ctx, platform, func() (err error) {
		stored, err = admin.ImportAccount(ctx, account, cookie)
		return err
	})
	return stored, err
}

func runLocalList(ctx context.Context, o accountListOptions, out io.Writer, deps serveDeps) error {
	l, err := openLocalAccounts(ctx, o.Dir, deps)
	if err != nil {
		return fmt.Errorf("account list: %w", err)
	}
	defer l.close()
	accounts, _, err := server.ListAccounts(ctx, l.admins)
	if err != nil {
		return fmt.Errorf("account list: %w", err)
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(accounts)
}

// openLocalAccounts opens the store for an account command. It reads no config
// file: the Platforms of the config store no Account, and mail would need its
// API key in the environment of the command.
func openLocalAccounts(ctx context.Context, dir string, deps serveDeps) (*local, error) {
	dir, err := localDir(dir)
	if err != nil {
		return nil, err
	}
	// The command prints its own error, so the log lines of it only repeat it.
	return openLocal(ctx, dir, &config.Config{Limits: config.DefaultLimits}, slog.LevelError, deps)
}

func openLocal(ctx context.Context, dir string, cfg *config.Config, level slog.Level, deps serveDeps) (*local, error) {
	ownerOnlyFiles()
	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewJSONHandler(deps.logOut, &slog.HandlerOptions{Level: level})))
	mailAdapter, err := newMailAdapter(cfg, deps.getenv, redactor, logger)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	db, err := store.OpenShared(ctx, filepath.Join(dir, "reach.db"))
	if err != nil {
		return nil, err
	}
	l := &local{db: db}
	// The first start stores a device identity per Platform. A second process
	// that starts at the same time must load it instead of storing its own.
	err = db.Exclusive(ctx, store.StartLock, func() (err error) {
		l.platforms, err = newPlatforms(cfg, mailAdapter, db, logger, redactor, deps)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return l, nil
}

// guard runs call while no other process works on platform, on the newest
// stored sessions. A platform rotates the cookies of a session, so a process
// that worked from its own copy would bring back an old one. A Platform that
// keeps a connection open ends it before the next process gets its turn.
func (l *local) guard(ctx context.Context, platform string, call func() error) error {
	stored, ok := l.admins[platform].(interface {
		Reload(ctx context.Context) error
	})
	if !ok {
		return call()
	}
	wait, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	err := l.db.Exclusive(wait, platform, func() error {
		if open, ok := stored.(interface{ Release() }); ok {
			defer open.Release()
		}
		if err := stored.Reload(ctx); err != nil {
			return &tools.Error{Code: tools.CodeInternal, Msg: "stored accounts not readable", Err: err}
		}
		return call()
	})
	if errors.Is(err, store.ErrBusy) {
		return &tools.Error{Code: tools.CodeRateLimited, Msg: "other calls on " + platform + " are still running; retry later", Err: err}
	}
	return err
}

// localDir returns dir, or the default directory of the local accounts.
func localDir(dir string) (string, error) {
	if dir != "" {
		return dir, nil
	}
	base := os.UserConfigDir
	if runtime.GOOS == "windows" {
		// The config directory of Windows is in the roaming profile, which a
		// domain copies to a server.
		base = os.UserCacheDir
	}
	root, err := base()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "reach-mcp"), nil
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

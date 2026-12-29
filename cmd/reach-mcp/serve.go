package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"syscall"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	golinkedin "github.com/CappyT/go-linkedin"
	greddit "github.com/CappyT/go-reddit"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/amazon"
	"github.com/CappyT/reach-mcp/internal/platform/instagram"
	"github.com/CappyT/reach-mcp/internal/platform/linkedin"
	"github.com/CappyT/reach-mcp/internal/platform/mail"
	"github.com/CappyT/reach-mcp/internal/platform/reddit"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// shutdownGrace is how long SIGTERM waits for the requests in flight.
const shutdownGrace = 20 * time.Second

// serveDeps holds what tests replace: the log destination, the Reddit,
// LinkedIn and Instagram endpoints, the environment, and a hook that learns
// the bound MCP address.
type serveDeps struct {
	logOut        io.Writer
	redditOpts    []greddit.Option
	linkedinOpts  []golinkedin.Option
	instagramOpts []goinstagram.Option
	// getenv reads the API key variables of the mail Accounts. A nil getenv
	// selects os.Getenv.
	getenv func(string) string
	ready  func(mcpAddr string)
}

func runServe(ctx context.Context, o serveOptions, deps serveDeps) error {
	// Before anything opens a file: the database, its -wal and -shm, and the
	// admin socket are owner-only.
	syscall.Umask(0o077)

	redactor := server.NewRedactor()
	logger := slog.New(redactor.Handler(slog.NewJSONHandler(deps.logOut, &slog.HandlerOptions{Level: o.LogLevel})))

	cfg, err := loadConfig(o.Config)
	if err != nil {
		return err
	}
	mailAdapter, err := newMailAdapter(cfg, deps.getenv, redactor, logger)
	if err != nil {
		return err
	}
	db, err := store.Open(ctx, o.DB)
	if err != nil {
		return err
	}
	defer db.Close()

	sessions, err := reddit.NewSessions(db, logger, redactor.Add, deps.redditOpts...)
	if err != nil {
		return fmt.Errorf("reddit: %w", err)
	}
	adapter, err := reddit.NewAdapter(sessions, cfg.Limits, logger, nil)
	if err != nil {
		return fmt.Errorf("reddit: %w", err)
	}
	linkedinSessions, err := linkedin.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.linkedinOpts...)
	if err != nil {
		return fmt.Errorf("linkedin: %w", err)
	}
	instagramSessions, err := instagram.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.instagramOpts...)
	if err != nil {
		return fmt.Errorf("instagram: %w", err)
	}
	toolList := append(adapter.Tools(), linkedin.NewAdapter(linkedinSessions, cfg.Limits, logger).Tools()...)
	toolList = append(toolList, instagram.NewAdapter(instagramSessions, cfg.Limits, logger).Tools()...)
	admins := map[string]server.AccountAdmin{"reddit": sessions, "linkedin": linkedinSessions, "instagram": instagramSessions}
	if mailAdapter != nil {
		toolList = append(toolList, mailAdapter.Tools()...)
		admins["mail"] = mailAdapter
	}
	if cfg.Amazon != nil {
		amazonAdapter, err := amazon.NewAdapter(*cfg.Amazon, cfg.Limits, nil, logger, nil)
		if err != nil {
			return err
		}
		toolList = append(toolList, amazonAdapter.Tools()...)
		admins["amazon"] = amazonAdapter
	}
	mcpHandler, err := server.NewMCPHandler(cfg.Clients, toolList)
	if err != nil {
		return err
	}

	mcpLn, err := net.Listen("tcp", o.Listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", o.Listen, err)
	}
	adminLn, err := server.ListenAdmin(o.AdminSocket)
	if err != nil {
		mcpLn.Close()
		return err
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "serving",
		slog.String("mcp", mcpLn.Addr().String()),
		slog.String("admin_socket", o.AdminSocket),
		slog.Int("clients", len(cfg.Clients)))
	if deps.ready != nil {
		deps.ready(mcpLn.Addr().String())
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() {
		errs <- server.Serve(ctx, mcpLn, server.NewHTTPHandler(mcpHandler, db, logger), shutdownGrace, logger)
	}()
	go func() {
		errs <- server.Serve(ctx, adminLn, server.NewAdminHandler(admins, logger), shutdownGrace, logger)
	}()

	// The first server to stop, by SIGTERM or by a failure, stops the other.
	err = <-errs
	cancel()
	err = errors.Join(err, <-errs)
	logger.LogAttrs(context.WithoutCancel(ctx), slog.LevelInfo, "stopped")
	return err
}

// newMailAdapter reads the API key of each mail Account from the environment,
// registers every key with the redactor, and builds the adapter. A config
// without a mail section builds none. It refuses an unset or empty variable.
func newMailAdapter(cfg *config.Config, getenv func(string) string, redactor *server.Redactor, logger *slog.Logger) (*mail.Adapter, error) {
	if cfg.Mail == nil {
		return nil, nil
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	keys := make(map[string]string, len(cfg.Mail.Accounts))
	for _, a := range cfg.Mail.Accounts {
		keys[a.Name] = getenv(a.APIKeyEnv)
		if keys[a.Name] != "" {
			redactor.Add(keys[a.Name])
		}
	}
	return mail.NewAdapter(*cfg.Mail, cfg.Limits, keys, nil, logger, nil)
}

func loadConfig(path string) (*config.Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, err := config.Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

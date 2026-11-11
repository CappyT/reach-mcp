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

	greddit "github.com/CappyT/go-reddit"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/reddit"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// shutdownGrace is how long SIGTERM waits for the requests in flight.
const shutdownGrace = 20 * time.Second

// serveDeps holds what tests replace: the log destination, the Reddit
// endpoints, and a hook that learns the bound MCP address.
type serveDeps struct {
	logOut     io.Writer
	redditOpts []greddit.Option
	ready      func(mcpAddr string)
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
	mcpHandler, err := server.NewMCPHandler(cfg.Clients, adapter.Tools())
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
		admin := server.NewAdminHandler(map[string]server.AccountAdmin{"reddit": sessions}, logger)
		errs <- server.Serve(ctx, adminLn, admin, shutdownGrace, logger)
	}()

	// The first server to stop, by SIGTERM or by a failure, stops the other.
	err = <-errs
	cancel()
	err = errors.Join(err, <-errs)
	logger.LogAttrs(context.WithoutCancel(ctx), slog.LevelInfo, "stopped")
	return err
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

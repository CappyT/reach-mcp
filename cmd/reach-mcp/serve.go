package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"slices"
	"time"

	goinstagram "github.com/CappyT/go-instagram"
	golinkedin "github.com/CappyT/go-linkedin"
	greddit "github.com/CappyT/go-reddit"
	gotelegram "github.com/CappyT/go-telegram"
	gotwitter "github.com/CappyT/go-twitter"
	goyoutube "github.com/CappyT/go-youtube"

	"github.com/CappyT/reach-mcp/internal/config"
	"github.com/CappyT/reach-mcp/internal/platform/amazon"
	"github.com/CappyT/reach-mcp/internal/platform/instagram"
	"github.com/CappyT/reach-mcp/internal/platform/linkedin"
	"github.com/CappyT/reach-mcp/internal/platform/mail"
	"github.com/CappyT/reach-mcp/internal/platform/reddit"
	"github.com/CappyT/reach-mcp/internal/platform/telegram"
	"github.com/CappyT/reach-mcp/internal/platform/twitter"
	"github.com/CappyT/reach-mcp/internal/platform/youtube"
	"github.com/CappyT/reach-mcp/internal/server"
	"github.com/CappyT/reach-mcp/internal/store"
)

// shutdownGrace is how long SIGTERM waits for the requests in flight.
const shutdownGrace = 20 * time.Second

// serveDeps holds what tests replace: the log destination, the Reddit,
// LinkedIn, Instagram, YouTube, Telegram and X endpoints, the environment, and
// a hook that learns the bound MCP address.
type serveDeps struct {
	logOut        io.Writer
	redditOpts    []greddit.Option
	linkedinOpts  []golinkedin.Option
	instagramOpts []goinstagram.Option
	youtubeOpts   []goyoutube.Option
	telegramOpts  []gotelegram.Option
	twitterOpts   []gotwitter.Option
	// getenv reads the API key variables of the mail Accounts and the api_id of
	// a Telegram login. A nil getenv selects os.Getenv.
	getenv func(string) string
	ready  func(mcpAddr string)
}

func runServe(ctx context.Context, o serveOptions, deps serveDeps) error {
	// Before anything opens a file: the database, its -wal and -shm, and the
	// admin socket are owner-only.
	ownerOnlyFiles()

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

	p, err := newPlatforms(cfg, mailAdapter, db, logger, redactor, deps)
	if err != nil {
		return err
	}
	defer p.close()
	approvals, err := newApprovals(ctx, cfg, db, p.tools, deps.getenv, redactor, logger)
	if err != nil {
		return err
	}
	mcpHandler, err := server.NewMCPHandler(cfg.Clients, p.tools, approvals)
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
	dropped := make(chan struct{})
	go func() {
		defer close(dropped)
		server.DropExpiredPictures(ctx, db, logger)
	}()
	errs := make(chan error, 2)
	go func() {
		errs <- server.Serve(ctx, mcpLn, server.NewHTTPHandler(mcpHandler, db, approvals, logger), shutdownGrace, logger)
	}()
	go func() {
		errs <- server.Serve(ctx, adminLn, server.NewAdminHandler(p.admins, logger), shutdownGrace, logger)
	}()

	// The first server to stop, by SIGTERM or by a failure, stops the other.
	err = <-errs
	cancel()
	err = errors.Join(err, <-errs)
	<-dropped
	logger.LogAttrs(context.WithoutCancel(ctx), slog.LevelInfo, "stopped")
	return err
}

// platforms holds the tools and the Account admins of every Platform that the
// config selects.
type platforms struct {
	tools  []server.Tool
	admins map[string]server.AccountAdmin
	// close ends the connections that outlive a call.
	close func()
}

func newPlatforms(cfg *config.Config, mailAdapter *mail.Adapter, db *store.DB, logger *slog.Logger, redactor *server.Redactor, deps serveDeps) (*platforms, error) {
	redditSessions, err := reddit.NewSessions(db, logger, redactor.Add, deps.redditOpts...)
	if err != nil {
		return nil, fmt.Errorf("reddit: %w", err)
	}
	redditAdapter, err := reddit.NewAdapter(redditSessions, cfg.Limits, logger, nil)
	if err != nil {
		return nil, fmt.Errorf("reddit: %w", err)
	}
	linkedinSessions, err := linkedin.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.linkedinOpts...)
	if err != nil {
		return nil, fmt.Errorf("linkedin: %w", err)
	}
	instagramSessions, err := instagram.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.instagramOpts...)
	if err != nil {
		return nil, fmt.Errorf("instagram: %w", err)
	}
	youtubeSessions, err := youtube.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.youtubeOpts...)
	if err != nil {
		return nil, fmt.Errorf("youtube: %w", err)
	}
	telegramSessions, err := telegram.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.telegramOpts...)
	if err != nil {
		return nil, fmt.Errorf("telegram: %w", err)
	}
	twitterSessions, err := twitter.NewSessions(db, cfg.Limits, logger, redactor.Add, nil, deps.twitterOpts...)
	if err != nil {
		return nil, fmt.Errorf("x: %w", err)
	}
	p := &platforms{
		tools: slices.Concat(
			redditAdapter.Tools(),
			linkedin.NewAdapter(linkedinSessions, cfg.Limits, logger).Tools(),
			instagram.NewAdapter(instagramSessions, cfg.Limits, logger).Tools(),
			youtube.NewAdapter(youtubeSessions, cfg.Limits, logger).Tools(),
			telegram.NewAdapter(telegramSessions, cfg.Limits, logger).Tools(),
			twitter.NewAdapter(twitterSessions, cfg.Limits, logger).Tools(),
		),
		admins: map[string]server.AccountAdmin{"reddit": redditSessions, "linkedin": linkedinSessions, "instagram": instagramSessions, "youtube": youtubeSessions, "telegram": telegramSessions, "x": twitterSessions},
		close:  telegramSessions.Close,
	}
	if mailAdapter != nil {
		p.tools = append(p.tools, mailAdapter.Tools()...)
		p.admins["mail"] = mailAdapter
	}
	if cfg.Amazon != nil {
		amazonAdapter, err := amazon.NewAdapter(*cfg.Amazon, cfg.Limits, nil, logger, nil)
		if err != nil {
			return nil, err
		}
		p.tools = append(p.tools, amazonAdapter.Tools()...)
		p.admins["amazon"] = amazonAdapter
	}
	return p, nil
}

// newApprovals returns nil for a config without an approvals section.
func newApprovals(ctx context.Context, cfg *config.Config, db *store.DB, all []server.Tool, getenv func(string) string, redactor *server.Redactor, logger *slog.Logger) (*server.Approvals, error) {
	if cfg.Approvals == nil {
		return nil, nil
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	var token string
	if name := cfg.Approvals.Ntfy.TokenEnv; name != "" {
		if token = getenv(name); token == "" {
			return nil, fmt.Errorf("approvals: the ntfy token in %s is unset or empty", name)
		}
		redactor.Add(token)
	}
	return server.NewApprovals(ctx, db, *cfg.Approvals, token, cfg.Clients, all, logger)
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

package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// healthTimeout bounds the database ping of /healthz.
const healthTimeout = 2 * time.Second

// Pinger is what /healthz checks: the database.
type Pinger interface {
	Ping(ctx context.Context) error
}

// NewHTTPHandler routes /mcp to mcpHandler, which carries its own bearer
// auth, and /healthz, without auth, to a database ping.
func NewHTTPHandler(mcpHandler http.Handler, db Pinger, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", mcpHandler)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthTimeout)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			logger.LogAttrs(ctx, slog.LevelError, "healthz: database ping failed", slog.String("error", err.Error()))
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "ok\n")
	})
	return mux
}

// Serve serves h on ln until ctx ends. Then it stops taking connections and
// waits up to grace for the requests in flight. It sets no write timeout,
// because streamable HTTP keeps SSE responses open.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, grace time.Duration, logger *slog.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if errors.Is(err, context.DeadlineExceeded) {
		logger.LogAttrs(ctx, slog.LevelWarn, "shutdown grace ended with requests in flight",
			slog.String("addr", ln.Addr().String()))
		err = srv.Close()
	}
	if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return err
}

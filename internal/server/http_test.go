package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type pinger struct{ err error }

func (p pinger) Ping(context.Context) error { return p.err }

func TestHealthz(t *testing.T) {
	mcp := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	for name, tc := range map[string]struct {
		db   Pinger
		want int
	}{
		"database up":   {pinger{}, http.StatusOK},
		"database down": {pinger{errors.New("disk gone")}, http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(NewHTTPHandler(mcp, tc.db, nil, slog.New(slog.DiscardHandler)))
			defer srv.Close()
			res, err := http.Get(srv.URL + "/healthz")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != tc.want {
				t.Errorf("/healthz = %d, want %d", res.StatusCode, tc.want)
			}
		})
	}
}

func TestMCPRouteReachesTheMCPHandler(t *testing.T) {
	mcp := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	srv := httptest.NewServer(NewHTTPHandler(mcp, pinger{}, nil, slog.New(slog.DiscardHandler)))
	defer srv.Close()
	res, err := http.Post(srv.URL+"/mcp", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusTeapot {
		t.Errorf("/mcp = %d, want the MCP handler's answer", res.StatusCode)
	}
}

// serveSlow serves a handler that answers after release closes, and returns
// the address and the result channel of Serve.
func serveSlow(t *testing.T, ctx context.Context, grace time.Duration, started, release chan struct{}) (string, chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		io.WriteString(w, "done")
	})
	result := make(chan error, 1)
	go func() { result <- Serve(ctx, ln, h, grace, slog.New(slog.DiscardHandler)) }()
	return "http://" + ln.Addr().String(), result
}

func TestServeFinishesInFlightRequests(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started, release := make(chan struct{}), make(chan struct{})
	url, result := serveSlow(t, ctx, 5*time.Second, started, release)

	body := make(chan string, 1)
	go func() {
		res, err := http.Get(url)
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		body <- string(b)
	}()
	<-started
	cancel() // SIGTERM while the request runs
	time.Sleep(50 * time.Millisecond)
	close(release)

	if got := <-body; got != "done" {
		t.Errorf("in-flight request got %q, want it finished", got)
	}
	if err := <-result; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

func TestServeStopsAfterTheGrace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	url, result := serveSlow(t, ctx, 100*time.Millisecond, started, release)

	go func() {
		if res, err := http.Get(url); err == nil {
			res.Body.Close()
		}
	}()
	<-started
	cancel()
	select {
	case <-result:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve still waits for a hung request after the grace")
	}
}

func TestServeEndsSSEStreamsAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(opened)
		<-r.Context().Done()
	})
	result := make(chan error, 1)
	go func() { result <- Serve(ctx, ln, h, 10*time.Second, slog.New(slog.DiscardHandler)) }()

	req, _ := http.NewRequest(http.MethodGet, "http://"+ln.Addr().String(), nil)
	req.Header.Set("Accept", "text/event-stream")
	go func() {
		if res, err := http.DefaultClient.Do(req); err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}()
	<-opened
	start := time.Now()
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Errorf("Serve = %v", err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("shutdown with an open SSE stream took %v", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an open SSE stream held the shutdown")
	}
}

package amazon

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	goamazon "github.com/CappyT/go-amazon"
	"github.com/CappyT/reach-mcp/internal/server"
)

// fetch runs one storefront search of the Account through call.do.
func fetch(ctx context.Context, f *fixture, query string) error {
	return f.call("amazon_search").do(ctx, func(ctx context.Context, s *goamazon.Session) error {
		_, err := s.Search(ctx, query)
		return err
	})
}

// toolText is the text an Agent reads for err.
func toolText(f *fixture, err error) string {
	return server.ToolError(context.Background(), f.a.logger, platform, testAccount, err, f.a.mapError).Error()
}

// The bubble of synctest turns the sleeps of go-amazon between retries into
// no wait.
func TestABlockHoldsTheAccountAndTheNextCallStartsANewSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		answers := []reply{{Status: 200, Body: "<html></html>", Cookie: true}, status(503), status(503), status(503)}
		f.amazon.handleFunc("/s", func(url.Values) reply {
			n := f.amazon.count()
			if n <= len(answers) {
				return answers[n-1]
			}
			return reply{Status: 200, Body: "<html></html>"}
		})
		ctx := t.Context()

		if err := fetch(ctx, f, "one"); err != nil {
			t.Fatal(err)
		}
		if err := fetch(ctx, f, "two"); err == nil || !strings.HasPrefix(toolText(f, err), "rate_limited: retry after ") {
			t.Fatalf("blocked call: %v", err)
		}
		reqs := f.amazon.sent()
		if len(reqs) != 4 {
			t.Fatalf("requests = %d, want 1 + 3 (go-amazon retries a 503 twice)", len(reqs))
		}
		if !strings.Contains(reqs[1].Cookie, "session-id=") {
			t.Errorf("the second call did not reuse the session: cookie %q", reqs[1].Cookie)
		}

		err := fetch(ctx, f, "three")
		if text := toolText(f, err); !strings.HasPrefix(text, "rate_limited: retry after ") {
			t.Fatalf("call during the hold: %q", text)
		}
		if n := f.amazon.count(); n != 4 {
			t.Fatalf("a call during the hold sent %d requests", n-4)
		}

		f.clock.Advance(holdAfterBlock)
		if err := fetch(ctx, f, "four"); err != nil {
			t.Fatal(err)
		}
		reqs = f.amazon.sent()
		if len(reqs) != 5 || reqs[4].Cookie != "" {
			t.Fatalf("after the hold: %d requests, last cookie %q; want a new session without a cookie", len(reqs), reqs[len(reqs)-1].Cookie)
		}
	})
}

func TestAServerErrorFailsWithoutAHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		f.amazon.handleFunc("/s", func(url.Values) reply {
			if f.amazon.count() == 1 {
				return status(500)
			}
			return okPage("<html></html>")
		})
		err := fetch(t.Context(), f, "one")
		if text := toolText(f, err); text != "upstream: amazon answered HTTP 500" {
			t.Fatalf("text = %q", text)
		}
		if n := f.amazon.count(); n != 1 {
			t.Fatalf("a 500 sent %d requests, want 1", n)
		}
		if err := fetch(t.Context(), f, "two"); err != nil {
			t.Fatalf("the Account was held after a 500: %v", err)
		}
	})
}

func TestCallsOfOneAccountRunOneAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		f.amazon.handle("/s", okPage("<html></html>"))
		f.amazon.gate = make(chan struct{})
		var wg sync.WaitGroup
		for _, q := range []string{"one", "two"} {
			wg.Go(func() {
				if err := fetch(t.Context(), f, q); err != nil {
					t.Error(err)
				}
			})
		}
		synctest.Wait()
		if n := f.amazon.count(); n != 1 {
			t.Fatalf("with the first call in flight, %d requests reached the storefront, want 1", n)
		}
		close(f.amazon.gate)
		wg.Wait()
		if n := f.amazon.count(); n != 2 {
			t.Fatalf("requests = %d, want 2", n)
		}
		if f.amazon.peak != 1 {
			t.Errorf("peak in flight = %d, want 1", f.amazon.peak)
		}
	})
}

func TestAWaitingCallEndsWithTheCallDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		f.amazon.handle("/s", okPage("<html></html>"))
		f.amazon.gate = make(chan struct{})
		first := make(chan error, 1)
		go func() { first <- fetch(t.Context(), f, "one") }()
		synctest.Wait()

		// Shorter than the 10 s timeout of the test http.Client, so that the first call is still in flight.
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		err := fetch(ctx, f, "two")
		if text := toolText(f, err); text != "upstream: amazon did not answer before the call deadline" {
			t.Fatalf("text = %q", text)
		}
		if n := f.amazon.count(); n != 1 {
			t.Errorf("requests = %d, want 1", n)
		}
		close(f.amazon.gate)
		if err := <-first; err != nil {
			t.Fatal(err)
		}
	})
}

func TestATransportErrorLeavesNoURLOrQueryInTheLogs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		f.amazon.handle("/s", reply{Err: errors.New("connection reset by peer")})
		err := fetch(t.Context(), f, "secret-query-xyz")
		if _, ok := errors.AsType[*url.Error](err); ok {
			t.Fatalf("err is still a *url.Error: %v", err)
		}
		if text := toolText(f, err); text != "upstream: amazon call failed" {
			t.Fatalf("text = %q", text)
		}
		logs := f.logs.String()
		if !strings.Contains(logs, `"level":"WARN"`) {
			t.Fatalf("no warning in the logs:\n%s", logs)
		}
		for _, leak := range []string{"secret-query-xyz", "amazon.it", "https://"} {
			if strings.Contains(logs, leak) {
				t.Errorf("the logs hold %q:\n%s", leak, logs)
			}
		}
	})
}

func TestTheDebugLineHoldsAccountOpStatusAndTheRateLimitFlag(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		blocked := false
		f.amazon.handleFunc("/s", func(url.Values) reply {
			switch {
			case blocked:
				return status(503)
			case f.amazon.count() == 1:
				return okPage("<html></html>")
			}
			return reply{Err: errors.New("connection reset by peer")}
		})
		ctx := t.Context()
		fetch(ctx, f, "ok")
		fetch(ctx, f, "transport")
		blocked = true
		fetch(ctx, f, "blocked")
		fetch(ctx, f, "held")

		type line struct {
			ok          bool
			status      float64
			rateLimited bool
		}
		want := []line{{true, 200, false}, {false, 0, false}, {false, 503, true}, {false, 0, true}}
		var got []line
		for _, rec := range logRecords(t, f.logs) {
			if rec["msg"] != "amazon call" {
				continue
			}
			if rec["account"] != testAccount || rec["op"] != "amazon_search" {
				t.Errorf("record = %v", rec)
			}
			got = append(got, line{rec["ok"].(bool), rec["status"].(float64), rec["rate_limited"].(bool)})
		}
		if len(got) != len(want) {
			t.Fatalf("debug lines = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("line %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	})
}

func TestA429HoldsTheAccountToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t, nil)
		f.amazon.handle("/s", status(429))
		err := fetch(t.Context(), f, "one")
		if text := toolText(f, err); !strings.HasPrefix(text, "rate_limited: retry after ") {
			t.Fatalf("text = %q", text)
		}
		if n := f.amazon.count(); n != 3 {
			t.Fatalf("requests = %d, want 3", n)
		}
	})
}

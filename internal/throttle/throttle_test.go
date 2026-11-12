package throttle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	slept time.Duration
}

func newFakeClock(now time.Time) *fakeClock { return &fakeClock{now: now} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.Advance(d)
	c.mu.Lock()
	c.slept += d
	c.mu.Unlock()
	return nil
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Slept() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.slept
}

var start = time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)

// errTest429 stands for a Platform's HTTP 429 in these tests.
var errTest429 = errors.New("http 429")

// newThrottle fills the Platform hooks with a test 429 and a 10-minute
// wall-clock window when cfg leaves them empty.
func newThrottle(t *testing.T, cfg Config, clock Clock) *Throttle {
	t.Helper()
	if cfg.IsRateLimited == nil {
		cfg.IsRateLimited = func(err error) bool { return errors.Is(err, errTest429) }
	}
	if cfg.WindowEnd == nil {
		cfg.WindowEnd = func(now time.Time, _ error) time.Time { return now.Truncate(10 * time.Minute).Add(10 * time.Minute) }
	}
	th, err := New(cfg, clock)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func mustDo(t *testing.T, th *Throttle, account string) {
	t.Helper()
	if err := th.Do(t.Context(), account, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("Do(%s) = %v", account, err)
	}
}

func TestBurstThenWait(t *testing.T) {
	clock := newFakeClock(start)
	th := newThrottle(t, Config{RatePerMinute: 60, Burst: 2, MaxWait: 5 * time.Second}, clock)

	mustDo(t, th, "a")
	mustDo(t, th, "a")
	if got := clock.Slept(); got != 0 {
		t.Fatalf("slept %v inside the burst, want 0", got)
	}

	mustDo(t, th, "a")
	if got := clock.Slept(); got != time.Second {
		t.Fatalf("slept %v after the burst, want 1s", got)
	}
}

func TestAccountsAreIndependent(t *testing.T) {
	clock := newFakeClock(start)
	th := newThrottle(t, Config{RatePerMinute: 6, Burst: 1, MaxWait: time.Second}, clock)

	mustDo(t, th, "a")
	err := th.Do(t.Context(), "a", func(context.Context) error { return nil })
	if _, ok := errors.AsType[*RateLimitedError](err); !ok {
		t.Fatalf("second call for a = %v, want RateLimitedError", err)
	}

	mustDo(t, th, "b")
	if got := clock.Slept(); got != 0 {
		t.Fatalf("slept %v, want 0", got)
	}
}

func TestRateLimitedPastMaxWait(t *testing.T) {
	clock := newFakeClock(start)
	th := newThrottle(t, Config{RatePerMinute: 6, Burst: 1, MaxWait: 5 * time.Second}, clock)

	mustDo(t, th, "a")

	called := false
	err := th.Do(t.Context(), "a", func(context.Context) error { called = true; return nil })
	rl, ok := errors.AsType[*RateLimitedError](err)
	if !ok {
		t.Fatalf("err = %v, want RateLimitedError", err)
	}
	if called {
		t.Fatal("fn ran past max wait")
	}
	if want := start.Add(10 * time.Second); !rl.RetryAt.Equal(want) {
		t.Fatalf("RetryAt = %v, want %v", rl.RetryAt, want)
	}
	if want := "rate_limited: retry after 2026-11-11T10:00:10Z"; rl.Error() != want {
		t.Fatalf("Error() = %q, want %q", rl.Error(), want)
	}
	if got := clock.Slept(); got != 0 {
		t.Fatalf("slept %v, want 0", got)
	}

	// The refused call returned its token: at RetryAt the bucket holds one token.
	clock.Advance(10 * time.Second)
	mustDo(t, th, "a")
	if got := clock.Slept(); got != 0 {
		t.Fatalf("slept %v after the refused call, want 0", got)
	}
}

func TestCanceledWaitReturnsToken(t *testing.T) {
	clock := newFakeClock(start)
	th := newThrottle(t, Config{RatePerMinute: 60, Burst: 1, MaxWait: 5 * time.Second}, clock)

	mustDo(t, th, "a")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := th.Do(ctx, "a", func(context.Context) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}

	clock.Advance(time.Second)
	mustDo(t, th, "a")
	if got := clock.Slept(); got != 0 {
		t.Fatalf("slept %v, want 0", got)
	}
}

func TestNewRejectsEmptyLimits(t *testing.T) {
	hooks := Config{
		IsRateLimited: func(error) bool { return false },
		WindowEnd:     func(now time.Time, _ error) time.Time { return now },
	}
	for _, cfg := range []Config{
		{Burst: 1, IsRateLimited: hooks.IsRateLimited, WindowEnd: hooks.WindowEnd},
		{RatePerMinute: 1, IsRateLimited: hooks.IsRateLimited, WindowEnd: hooks.WindowEnd},
		{RatePerMinute: 1, Burst: 1, WindowEnd: hooks.WindowEnd},
		{RatePerMinute: 1, Burst: 1, IsRateLimited: hooks.IsRateLimited},
	} {
		if _, err := New(cfg, nil); err == nil {
			t.Fatalf("New(%+v) succeeded", cfg)
		}
	}
}

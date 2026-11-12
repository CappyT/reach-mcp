package throttle

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestHoldUntilNextWindow(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"bare 429", errTest429},
		{"wrapped 429", fmt.Errorf("query: %w", errTest429)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock(time.Date(2026, 11, 11, 10, 3, 0, 0, time.UTC))
			th := newThrottle(t, Config{RatePerMinute: 600, Burst: 10, MaxWait: time.Second}, clock)
			boundary := time.Date(2026, 11, 11, 10, 10, 0, 0, time.UTC)

			err := th.Do(t.Context(), "a", func(context.Context) error { return tt.err })
			rl, ok := errors.AsType[*RateLimitedError](err)
			if !ok {
				t.Fatalf("err = %v, want RateLimitedError", err)
			}
			if !rl.RetryAt.Equal(boundary) {
				t.Fatalf("RetryAt = %v, want %v", rl.RetryAt, boundary)
			}
			if !errors.Is(err, tt.err) {
				t.Fatalf("err = %v, does not wrap the 429 cause", err)
			}

			calls := 0
			fn := func(context.Context) error { calls++; return nil }

			clock.Advance(6*time.Minute + 59*time.Second)
			err = th.Do(t.Context(), "a", fn)
			if rl, ok := errors.AsType[*RateLimitedError](err); !ok || !rl.RetryAt.Equal(boundary) {
				t.Fatalf("at 10:09:59 err = %v, want hold until %v", err, boundary)
			}
			if calls != 0 {
				t.Fatal("fn ran during the hold")
			}

			clock.Advance(time.Second)
			if err := th.Do(t.Context(), "a", fn); err != nil || calls != 1 {
				t.Fatalf("at 10:10 err = %v, calls = %d, want nil and 1", err, calls)
			}
		})
	}
}

func TestHoldIsPerAccount(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 11, 10, 3, 0, 0, time.UTC))
	th := newThrottle(t, Config{RatePerMinute: 600, Burst: 10, MaxWait: time.Second}, clock)

	_ = th.Do(t.Context(), "a", func(context.Context) error { return errTest429 })

	called := false
	if err := th.Do(t.Context(), "b", func(context.Context) error { called = true; return nil }); err != nil || !called {
		t.Fatalf("b: err = %v, called = %v, want nil and true", err, called)
	}
}

func TestOtherErrorsDoNotHold(t *testing.T) {
	clock := newFakeClock(start)
	th := newThrottle(t, Config{RatePerMinute: 600, Burst: 10, MaxWait: time.Second}, clock)

	boom := errors.New("503")
	if err := th.Do(t.Context(), "a", func(context.Context) error { return boom }); err != boom {
		t.Fatalf("err = %v, want the original error", err)
	}
	mustDo(t, th, "a")
}

// hookClock runs onSleep once, at the start of the first Sleep.
type hookClock struct {
	*fakeClock
	onSleep func()
}

func (c *hookClock) Sleep(ctx context.Context, d time.Duration) error {
	if f := c.onSleep; f != nil {
		c.onSleep = nil
		f()
	}
	return c.fakeClock.Sleep(ctx, d)
}

func TestWaiterFailsWhenAHoldStartsDuringItsWait(t *testing.T) {
	clock := &hookClock{fakeClock: newFakeClock(time.Date(2026, 11, 11, 10, 3, 0, 0, time.UTC))}
	th := newThrottle(t, Config{RatePerMinute: 60, Burst: 1, MaxWait: 10 * time.Second}, clock)
	mustDo(t, th, "a") // empties the bucket: the next call waits

	clock.onSleep = func() {
		_ = th.Do(t.Context(), "a", func(context.Context) error { return errTest429 })
	}
	ran := false
	err := th.Do(t.Context(), "a", func(context.Context) error { ran = true; return nil })
	if _, ok := errors.AsType[*RateLimitedError](err); !ok {
		t.Fatalf("err = %v, want RateLimitedError", err)
	}
	if ran {
		t.Fatal("the waiting call reached the Platform during the hold")
	}
}

// retryAfterError stands for a 429 that carries its own hold length.
type retryAfterError struct{ after time.Duration }

func (e *retryAfterError) Error() string { return "http 429" }

func TestHoldEndsWhereWindowEndTakesItFromTheError(t *testing.T) {
	clock := newFakeClock(time.Date(2026, 11, 11, 10, 3, 0, 0, time.UTC))
	th := newThrottle(t, Config{
		RatePerMinute: 600, Burst: 10, MaxWait: time.Second,
		IsRateLimited: func(err error) bool { _, ok := errors.AsType[*retryAfterError](err); return ok },
		WindowEnd: func(now time.Time, err error) time.Time {
			if e, ok := errors.AsType[*retryAfterError](err); ok {
				return now.Add(e.after)
			}
			return now.Add(time.Hour)
		},
	}, clock)

	err := th.Do(t.Context(), "a", func(context.Context) error {
		return fmt.Errorf("query: %w", &retryAfterError{after: 90 * time.Second})
	})
	rl, ok := errors.AsType[*RateLimitedError](err)
	if !ok {
		t.Fatalf("err = %v, want RateLimitedError", err)
	}
	end := time.Date(2026, 11, 11, 10, 4, 30, 0, time.UTC)
	if !rl.RetryAt.Equal(end) {
		t.Fatalf("RetryAt = %v, want %v", rl.RetryAt, end)
	}

	clock.Advance(89 * time.Second)
	if err := th.Do(t.Context(), "a", func(context.Context) error { return nil }); err == nil {
		t.Fatal("the Account was free before the end taken from the error")
	}
	clock.Advance(time.Second)
	mustDo(t, th, "a")
}

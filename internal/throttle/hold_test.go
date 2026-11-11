package throttle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
)

func TestHoldUntilNextWindow(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"query 429", errors.Join(gql.ErrRateLimited, errors.New("http 429"))},
		{"mint 429", auth.ErrRateLimited},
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

	_ = th.Do(t.Context(), "a", func(context.Context) error { return gql.ErrRateLimited })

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

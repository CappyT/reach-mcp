// Package throttle limits Platform requests per Account.
package throttle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Clock is the time source of a Throttle. Tests inject a fake one.
type Clock interface {
	Now() time.Time
	// Sleep blocks for d or until ctx is done, and returns ctx.Err() in the second case.
	Sleep(ctx context.Context, d time.Duration) error
}

// Config holds the limits of one Throttle. They apply to each Account.
type Config struct {
	RatePerMinute int
	Burst         int
	// MaxWait is the longest a single Do waits for budget.
	MaxWait time.Duration
	// IsRateLimited reports whether an error is the Platform's HTTP 429.
	IsRateLimited func(error) bool
	// WindowEnd returns when the Platform's rate-limit window that holds now
	// ends. err is the 429 error, for a Platform that sends the end in it. A
	// 429 holds the Account until then.
	WindowEnd func(now time.Time, err error) time.Time
	// Holds, when not nil, shares the holds with other processes.
	Holds Holds
}

// Holds keeps the end of the hold of each Account outside this process.
type Holds interface {
	// HoldUntil returns the zero time for an Account without a hold.
	HoldUntil(ctx context.Context, account string) (time.Time, error)
	SaveHold(ctx context.Context, account string, until time.Time) error
}

// ErrBudgetWait marks a call whose context ended while it waited for budget:
// it sent nothing.
var ErrBudgetWait = errors.New("throttle: context ended during the budget wait")

// RateLimitedError reports that a call was refused for rate reasons.
type RateLimitedError struct {
	// RetryAt is the earliest time a retry can succeed.
	RetryAt time.Time
	cause   error
}

func (e *RateLimitedError) Error() string {
	return "rate_limited: retry after " + e.RetryAt.UTC().Format(time.RFC3339)
}

// Unwrap returns the Platform error that caused a hold, or nil.
func (e *RateLimitedError) Unwrap() error { return e.cause }

// Throttle holds one request bucket per Account.
type Throttle struct {
	cfg   Config
	clock Clock

	mu       sync.Mutex
	accounts map[string]*account
}

type account struct {
	limiter *rate.Limiter

	mu        sync.Mutex
	holdUntil time.Time
}

// New returns a Throttle. A nil clock selects the system clock.
func New(cfg Config, clock Clock) (*Throttle, error) {
	if cfg.RatePerMinute < 1 || cfg.Burst < 1 {
		return nil, errors.New("throttle: rate_per_minute and burst must be at least 1")
	}
	if cfg.IsRateLimited == nil || cfg.WindowEnd == nil {
		return nil, errors.New("throttle: IsRateLimited and WindowEnd are required")
	}
	if clock == nil {
		clock = systemClock{}
	}
	return &Throttle{cfg: cfg, clock: clock, accounts: make(map[string]*account)}, nil
}

// Do takes one token from the bucket of the Account, waits for it for up to
// MaxWait, then runs fn. Past MaxWait, or while the Account is on hold, it
// returns a *RateLimitedError and does not run fn. When fn fails with an HTTP
// 429, Do holds the Account (see hold.go).
func (t *Throttle) Do(ctx context.Context, name string, fn func(context.Context) error) error {
	a := t.account(name)
	if t.cfg.Holds != nil {
		until, err := t.cfg.Holds.HoldUntil(ctx, name)
		if err != nil {
			return err
		}
		a.extend(until)
	}
	if err := a.held(t.clock.Now()); err != nil {
		return err
	}
	if err := t.reserve(ctx, a); err != nil {
		return err
	}
	err := fn(ctx)
	if err != nil && t.cfg.IsRateLimited(err) {
		until := t.cfg.WindowEnd(t.clock.Now(), err)
		if t.cfg.Holds != nil {
			if saveErr := t.cfg.Holds.SaveHold(context.WithoutCancel(ctx), name, until); saveErr != nil {
				err = errors.Join(err, saveErr)
			}
		}
		return a.hold(until, err)
	}
	return err
}

func (t *Throttle) account(name string) *account {
	t.mu.Lock()
	defer t.mu.Unlock()
	a, ok := t.accounts[name]
	if !ok {
		limit := rate.Limit(float64(t.cfg.RatePerMinute) / 60)
		a = &account{limiter: rate.NewLimiter(limit, t.cfg.Burst)}
		t.accounts[name] = a
	}
	return a
}

func (t *Throttle) reserve(ctx context.Context, a *account) error {
	now := t.clock.Now()
	r := a.limiter.ReserveN(now, 1)
	if !r.OK() {
		return fmt.Errorf("throttle: reservation refused")
	}
	delay := r.DelayFrom(now)
	if delay > t.cfg.MaxWait {
		r.CancelAt(now)
		return &RateLimitedError{RetryAt: now.Add(delay)}
	}
	if delay > 0 {
		if err := t.clock.Sleep(ctx, delay); err != nil {
			r.CancelAt(t.clock.Now())
			return fmt.Errorf("%w: %w", ErrBudgetWait, err)
		}
		// A 429 on another call can start a hold while this one sleeps.
		if err := a.held(t.clock.Now()); err != nil {
			r.CancelAt(t.clock.Now())
			return err
		}
	}
	return nil
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

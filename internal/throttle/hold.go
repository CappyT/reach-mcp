package throttle

import (
	"errors"
	"time"

	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
)

// Reddit counts GraphQL requests in fixed wall-clock windows of this length.
const window = 10 * time.Minute

func isRateLimited(err error) bool {
	return errors.Is(err, gql.ErrRateLimited) || errors.Is(err, auth.ErrRateLimited)
}

// hold blocks the Account until the next window starts and returns the error for the call that hit the 429.
func (a *account) hold(now time.Time, cause error) error {
	until := now.Truncate(window).Add(window)
	a.mu.Lock()
	if until.After(a.holdUntil) {
		a.holdUntil = until
	}
	a.mu.Unlock()
	return &RateLimitedError{RetryAt: until, cause: cause}
}

// held returns a *RateLimitedError while the Account is on hold.
func (a *account) held(now time.Time) error {
	a.mu.Lock()
	until := a.holdUntil
	a.mu.Unlock()
	if now.Before(until) {
		return &RateLimitedError{RetryAt: until}
	}
	return nil
}

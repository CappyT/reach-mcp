package throttle

import "time"

// hold blocks the Account until the given time and returns the error for the call that hit the 429.
func (a *account) hold(until time.Time, cause error) error {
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

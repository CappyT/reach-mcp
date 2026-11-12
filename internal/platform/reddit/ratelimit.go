package reddit

import (
	"errors"
	"time"

	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
)

// rateWindow is Reddit's fixed wall-clock window for GraphQL requests.
const rateWindow = 10 * time.Minute

// IsRateLimited reports a Reddit HTTP 429, from GraphQL or from the token
// mint. It is the throttle's IsRateLimited hook for Reddit.
func IsRateLimited(err error) bool {
	return errors.Is(err, gql.ErrRateLimited) || errors.Is(err, auth.ErrRateLimited)
}

// WindowEnd returns when the Reddit rate-limit window that holds now ends. It
// is the throttle's WindowEnd hook for Reddit.
func WindowEnd(now time.Time, _ error) time.Time {
	return now.Truncate(rateWindow).Add(rateWindow)
}

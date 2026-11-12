package reddit

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/CappyT/go-reddit/auth"
	"github.com/CappyT/go-reddit/gql"
)

func TestIsRateLimited(t *testing.T) {
	tests := map[string]struct {
		err  error
		want bool
	}{
		"query 429":  {errors.Join(gql.ErrRateLimited, errors.New("http 429")), true},
		"mint 429":   {fmt.Errorf("refresh: %w", auth.ErrRateLimited), true},
		"server 503": {errors.New("http 503"), false},
		"no error":   {nil, false},
		"not authed": {gql.ErrNotAuthenticated, false},
	}
	for name, tc := range tests {
		if got := IsRateLimited(tc.err); got != tc.want {
			t.Errorf("%s: IsRateLimited = %v, want %v", name, got, tc.want)
		}
	}
}

func TestWindowEndIsTheNextTenMinuteBoundary(t *testing.T) {
	at := func(h, m, s int) time.Time { return time.Date(2026, 11, 11, h, m, s, 0, time.UTC) }
	for _, tc := range []struct{ now, want time.Time }{
		{at(10, 3, 0), at(10, 10, 0)},
		{at(10, 9, 59), at(10, 10, 0)},
		{at(10, 10, 0), at(10, 20, 0)},
	} {
		if got := WindowEnd(tc.now, nil); !got.Equal(tc.want) {
			t.Errorf("WindowEnd(%v, nil) = %v, want %v", tc.now, got, tc.want)
		}
	}
}

func TestRateLimitWithNotAuthenticatedTextIsNotDead(t *testing.T) {
	err := errors.Join(gql.ErrRateLimited, gql.ErrNotAuthenticated)
	if got := deadReason(err); got != "" {
		t.Fatalf("deadReason(429 with NOT_AUTHENTICATED) = %q, want none", got)
	}
}

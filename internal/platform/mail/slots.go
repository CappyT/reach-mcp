package mail

import (
	"context"
	"sync"
)

// slots caps the requests in flight to one Stalwart account. The cap is the
// session's maxConcurrentRequests, read at each acquire, so a changed session
// takes effect without a restart.
type slots struct {
	mu   sync.Mutex
	busy int
	wake chan struct{}
}

// acquire waits until fewer than limit requests are in flight, or until ctx
// ends. A limit below 1 counts as 1.
func (s *slots) acquire(ctx context.Context, limit int) error {
	for {
		s.mu.Lock()
		if s.busy < max(limit, 1) {
			s.busy++
			s.mu.Unlock()
			return nil
		}
		if s.wake == nil {
			s.wake = make(chan struct{})
		}
		wake := s.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *slots) release() {
	s.mu.Lock()
	s.busy--
	if s.wake != nil {
		close(s.wake)
		s.wake = nil
	}
	s.mu.Unlock()
}

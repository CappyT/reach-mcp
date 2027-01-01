package telegram

import "context"

// maxCalls is the most calls that run at the same time.
const maxCalls = 64

// gate lets many calls run at the same time, or one import alone. It is a
// sync.RWMutex whose waits end with their context.
type gate struct {
	// running holds one entry for each call, and is full during an import.
	running chan struct{}
	// importing holds the import that fills running, so that two of them cannot
	// wait for each other.
	importing chan struct{}
}

func newGate() gate {
	return gate{running: make(chan struct{}, maxCalls), importing: make(chan struct{}, 1)}
}

func enter(ctx context.Context, c chan struct{}) error {
	select {
	case c <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// call waits until no import runs. The caller then calls done.
func (g gate) call(ctx context.Context) (done func(), err error) {
	if err := enter(ctx, g.running); err != nil {
		return nil, err
	}
	return func() { <-g.running }, nil
}

// alone waits until nothing else runs. The caller then calls done.
func (g gate) alone(ctx context.Context) (done func(), err error) {
	if err := enter(ctx, g.importing); err != nil {
		return nil, err
	}
	n := 0
	done = func() {
		for range n {
			<-g.running
		}
		<-g.importing
	}
	for ; n < cap(g.running); n++ {
		if err := enter(ctx, g.running); err != nil {
			done()
			return nil, err
		}
	}
	return done, nil
}

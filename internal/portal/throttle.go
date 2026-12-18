package portal

import (
	"context"
	"sync"
	"time"
)

// throttle serialises tasks and enforces a minimum gap between task starts.
// The slot is held until a task completes, so queued work never overlaps.
type throttle struct {
	slot    chan struct{}
	mu      sync.Mutex
	minGap  time.Duration
	lastRun time.Time
	now     func() time.Time
}

func newThrottle(minGap time.Duration) *throttle {
	t := &throttle{
		slot:   make(chan struct{}, 1),
		minGap: minGap,
		now:    time.Now,
	}
	t.slot <- struct{}{}
	return t
}

func (t *throttle) run(ctx context.Context, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.slot:
	}
	defer func() { t.slot <- struct{}{} }()

	t.mu.Lock()
	last := t.lastRun
	t.mu.Unlock()
	if !last.IsZero() && t.minGap > 0 {
		wait := t.minGap - t.now().Sub(last)
		if wait > 0 {
			if err := sleepContext(ctx, wait); err != nil {
				return err
			}
		}
	}

	t.mu.Lock()
	t.lastRun = t.now()
	t.mu.Unlock()

	if fn == nil {
		return nil
	}
	return fn()
}

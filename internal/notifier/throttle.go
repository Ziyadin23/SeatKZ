package notifier

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// throttle is what every worker passes before calling Telegram.
type throttle struct {
	limiter *rate.Limiter

	mu          sync.Mutex
	pausedUntil time.Time // set when Telegram says to slow down
}

func newThrottle() *throttle {
	// A burst of one spaces the messages evenly. A larger burst would let more
	// than the limit through within one second.
	return &throttle{limiter: rate.NewLimiter(messagesPerSecond, 1)}
}

// pause stops all sending for d.
func (t *throttle) pause(d time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if until := time.Now().Add(d); until.After(t.pausedUntil) {
		t.pausedUntil = until
	}
}

func (t *throttle) paused() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return time.Until(t.pausedUntil)
}

// wait blocks until one message may be sent, or ctx ends.
func (t *throttle) wait(ctx context.Context) error {
	for {
		if d := t.paused(); d > 0 {
			select {
			case <-time.After(d):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := t.limiter.Wait(ctx); err != nil {
			return err
		}
		// Another worker may have been told to wait while this one queued.
		if t.paused() <= 0 {
			return nil
		}
	}
}

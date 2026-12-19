// Package poll waits for a condition by checking it at an interval.
package poll

import (
	"context"
	"time"
)

// Poll calls check until it returns true, ctx ends, or limit intervals have
// passed. It returns whether check returned true.
func Poll(ctx context.Context, interval time.Duration, limit int, check func() bool) bool {
	for waited := 0; ; waited++ {
		if check() {
			return true
		}
		if waited >= limit || ctx.Err() != nil {
			return false
		}
		if interval <= 0 {
			continue
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

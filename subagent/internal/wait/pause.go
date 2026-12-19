package wait

import (
	"context"
	"time"
)

// Pause waits for d or until ctx is canceled. It reports whether the full
// interval elapsed; false means the caller should stop because ctx ended.
func Pause(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

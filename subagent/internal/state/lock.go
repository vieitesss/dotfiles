package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	defaultLockPollInterval = 250 * time.Millisecond
	defaultLockTimeout      = 60 * time.Second
)

// LockLaunches acquires an exclusive flock on the launch lock file, waiting up
// to one minute or until ctx is canceled, and returns a release function that
// unlocks and closes it. The kernel frees the lock automatically if the holder
// process dies.
func LockLaunches(ctx context.Context) (func(), error) {
	poll := defaultLockPollInterval
	if raw := os.Getenv("SUBAGENT_POLL_MS"); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms >= 0 {
			poll = time.Duration(ms) * time.Millisecond
		}
	}
	lockPath := filepath.Join(subagentHome(), "launch.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(defaultLockTimeout)
	for {
		if err := ctx.Err(); err != nil {
			_ = f.Close()
			return nil, err
		}
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return nil, err
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("another launch has held %s for a minute", lockPath)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(poll):
		}
	}
}

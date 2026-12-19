package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const defaultLockTimeout = 60 * time.Second

// LockLaunches acquires an exclusive flock on the launch lock file, waiting up
// to one minute or until ctx is canceled, and returns a release function that
// unlocks and closes it. The kernel frees the lock automatically if the holder
// process dies.
func LockLaunches(ctx context.Context) (func(), error) {
	lockPath := filepath.Join(subagentHome(), "launch.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	release := func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}

	if err := ctx.Err(); err != nil {
		_ = f.Close()
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return release, nil
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
		_ = f.Close()
		return nil, err
	}

	fmt.Fprintln(os.Stderr, "[subagent] waiting for another launch to finish")
	result := make(chan error, 1)
	go func() {
		for {
			err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
			if err == nil {
				result <- nil
				return
			}
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			_ = f.Close()
			result <- err
			return
		}
	}()
	discard := func() {
		go func() {
			if err := <-result; err == nil {
				release()
			}
		}()
	}

	timer := time.NewTimer(defaultLockTimeout)
	defer timer.Stop()
	select {
	case err := <-result:
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			release()
			return nil, err
		}
		return release, nil
	case <-ctx.Done():
		discard()
		return nil, ctx.Err()
	case <-timer.C:
		discard()
		return nil, fmt.Errorf("another launch has held %s for a minute", lockPath)
	}
}

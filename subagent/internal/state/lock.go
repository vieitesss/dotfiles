package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	defaultLockPollInterval = 250 * time.Millisecond
	defaultLockMaxTries     = 240
)

// Lock serializes concurrent Subagent launches with an exclusive flock on one file.
// The kernel frees the lock automatically if the holder process dies.
type Lock struct {
	path         string
	pollInterval time.Duration
	maxTries     int
	file         *os.File
}

// NewLock creates a Lock at stateHome/lock.
func NewLock(stateHome string) *Lock {
	return &Lock{
		path:         filepath.Join(stateHome, "lock"),
		pollInterval: defaultLockPollInterval,
		maxTries:     defaultLockMaxTries,
	}
}

// Acquire opens the lock file and waits up to one minute for an exclusive flock.
func (l *Lock) Acquire() error {
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}

	for tries := 0; ; {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			l.file = f
			return nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			_ = f.Close()
			return err
		}
		tries++
		if tries >= l.maxTries {
			_ = f.Close()
			return fmt.Errorf("another launch has held %s for a minute", l.path)
		}
		time.Sleep(l.pollInterval)
	}
}

// Release unlocks and closes the lock file if held by this Lock instance.
func (l *Lock) Release() error {
	if l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	unlockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	closeErr := f.Close()
	if unlockErr != nil {
		return unlockErr
	}
	return closeErr
}

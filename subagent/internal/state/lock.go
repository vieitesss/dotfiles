package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultLockPollInterval = 250 * time.Millisecond
	defaultLockMaxTries     = 240
)

// Lock serializes concurrent Subagent launches via a directory lock with dead-holder recovery.
type Lock struct {
	dir          string
	pollInterval time.Duration
	maxTries     int
	locked       bool
}

// NewLock creates a Lock under stateHome/lock.
func NewLock(stateHome string) *Lock {
	return &Lock{
		dir:          filepath.Join(stateHome, "lock"),
		pollInterval: defaultLockPollInterval,
		maxTries:     defaultLockMaxTries,
	}
}

// Acquire takes the lock, removing a stale lock when its holder PID is dead.
func (l *Lock) Acquire() error {
	if err := os.MkdirAll(filepath.Dir(l.dir), 0o755); err != nil {
		return err
	}
	for tries := 0; ; {
		err := os.Mkdir(l.dir, 0o755)
		if err == nil {
			pidData := []byte(strconv.Itoa(os.Getpid()) + "\n")
			if writeErr := writeFileAtomic(filepath.Join(l.dir, "pid"), pidData); writeErr != nil {
				_ = os.RemoveAll(l.dir)
				return writeErr
			}
			l.locked = true
			return nil
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}

		if pid, ok := readLockPID(filepath.Join(l.dir, "pid")); ok && !processAlive(pid) {
			_ = os.RemoveAll(l.dir)
			continue
		}

		tries++
		if tries >= l.maxTries {
			return fmt.Errorf("another launch has held %s for a minute; remove it if no launch is running", l.dir)
		}
		time.Sleep(l.pollInterval)
	}
}

// Release frees the lock if held by this Lock instance.
func (l *Lock) Release() error {
	if !l.locked {
		return nil
	}
	l.locked = false
	return os.RemoveAll(l.dir)
}

func readLockPID(path string) (int, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return !errors.Is(err, syscall.ESRCH)
}

// Package wait implements pure wait-loop decision logic and local worktree,
// screen, report, and recado inspection for `subagent wait`.
package wait

import (
	"fmt"
	"time"

	"subagent/internal/rex"
)

// Config parameterizes wait termination thresholds and target identity.
type Config struct {
	Name                  string
	Window                string
	Report                string
	IdleTimeout           time.Duration
	StallTimeout          time.Duration
	RexUnreachableTimeout time.Duration
}

// Observation captures one poll cycle's external readings.
type Observation struct {
	ReportPresent           bool
	InboxComplete           bool
	Process                 rex.AliveStatus
	AgentIdle               bool
	ErrorLine               string
	WorktreeChecked         bool
	LastWorktreeFingerprint uint64
}

// State holds the pure time-tracking state carried across poll cycles.
type State struct {
	IdleSince               time.Time
	StallSince              time.Time
	LastWorktreeFingerprint uint64
	RexUnreachableSince     time.Time
}

// Decision is the result of evaluating one Observation at timestamp now.
type Decision struct {
	Done   bool
	Reason string
	Line   string
	Err    error
}

// Decide evaluates one observation against the clock and prior state.
// It performs no I/O, runs no commands, and reads no clock.
func Decide(now time.Time, obs Observation, st State, cfg Config) (Decision, State) {
	next := st
	if obs.Process == rex.StatusUnknown {
		if next.RexUnreachableSince.IsZero() {
			next.RexUnreachableSince = now
		}
	} else {
		next.RexUnreachableSince = time.Time{}
	}

	if !obs.ReportPresent {
		next.IdleSince = time.Time{}
		if obs.ErrorLine != "" {
			return Decision{Done: true, Reason: "harness-error", Line: obs.ErrorLine}, next
		}
		if obs.Process == rex.StatusExited {
			return Decision{
				Done: true,
				Err:  fmt.Errorf("subagent %s (%s) exited without writing report %s", cfg.Name, cfg.Window, cfg.Report),
			}, next
		}
		if obs.WorktreeChecked {
			if obs.LastWorktreeFingerprint != next.LastWorktreeFingerprint {
				next.LastWorktreeFingerprint = obs.LastWorktreeFingerprint
				next.StallSince = now
			} else if now.Sub(next.StallSince) >= cfg.StallTimeout {
				return Decision{Done: true, Reason: "stalled"}, next
			}
		}
		return rexTimeout(now, next, cfg), next
	}

	if obs.InboxComplete {
		return Decision{Done: true, Reason: "inbox"}, next
	}
	if obs.Process == rex.StatusExited {
		return Decision{Done: true, Reason: "exited"}, next
	}
	if obs.AgentIdle {
		if next.IdleSince.IsZero() {
			next.IdleSince = now
		}
		if now.Sub(next.IdleSince) >= cfg.IdleTimeout {
			return Decision{Done: true, Reason: "idle"}, next
		}
	} else {
		next.IdleSince = time.Time{}
	}
	return rexTimeout(now, next, cfg), next
}

func rexTimeout(now time.Time, st State, cfg Config) Decision {
	if cfg.RexUnreachableTimeout <= 0 || st.RexUnreachableSince.IsZero() || now.Sub(st.RexUnreachableSince) < cfg.RexUnreachableTimeout {
		return Decision{}
	}
	return Decision{
		Done: true,
		Err:  fmt.Errorf("rex unreachable for %s while waiting on %s (%s)", cfg.RexUnreachableTimeout, cfg.Name, cfg.Window),
	}
}

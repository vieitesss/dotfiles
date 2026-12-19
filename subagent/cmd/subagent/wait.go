package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"subagent/internal/remote"
	"subagent/internal/rex"
	"subagent/internal/state"
	"subagent/internal/wait"
)

type waitOptions struct {
	target       string
	idleSeconds  int
	stallSeconds int
}

type waitResult struct {
	Window      string `json:"window"`
	Name        string `json:"name"`
	Report      string `json:"report"`
	Reason      string `json:"reason"`
	EnvProblems int    `json:"env_problems"`
	Line        string `json:"line,omitempty"`
}

func parseWaitArgs(args []string) (waitOptions, bool, error) {
	opts := waitOptions{
		idleSeconds:  60,
		stallSeconds: 1200,
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-h" || arg == "--help" {
			return opts, true, nil
		}
		if strings.HasPrefix(arg, "-") {
			flag, val, hasEq := strings.Cut(arg, "=")
			switch flag {
			case "--idle-seconds", "--stall-seconds":
				if !hasEq {
					if i+1 >= len(args) {
						return opts, false, fmt.Errorf("wait: %s needs a value", flag)
					}
					val = args[i+1]
					i++
				}
				n, err := parseNonNegInt(val)
				if err != nil {
					return opts, false, fmt.Errorf("wait: %s takes a non-negative integer, not %s", flag, val)
				}
				if flag == "--idle-seconds" {
					opts.idleSeconds = n
				} else {
					opts.stallSeconds = n
				}
			default:
				return opts, false, fmt.Errorf("wait: unexpected option: %s", arg)
			}
			continue
		}
		if opts.target != "" {
			return opts, false, fmt.Errorf("wait: unexpected argument: %s", arg)
		}
		opts.target = arg
	}
	return opts, false, nil
}

func parseNonNegInt(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("not digits")
		}
	}
	return strconv.Atoi(s)
}

func runWait(ctx context.Context, args []string, stdout io.Writer) error {
	opts, showHelp, err := parseWaitArgs(args)
	if err != nil {
		return err
	}
	if showHelp {
		_, err := io.WriteString(stdout, usageText)
		return err
	}
	if opts.target == "" {
		return errors.New("wait needs a WINDOW")
	}

	rexClient, err := rex.Find()
	if err != nil {
		return err
	}

	store := state.Open()
	rec, _, ok, err := resolveTarget(store, opts.target)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("unknown window or Subagent name: %s", opts.target)
	}
	if rec.Block == "" || rec.Name == "" || rec.Caller == "" || rec.Report == "" {
		return fmt.Errorf("incomplete window state for %s", rec.Window)
	}

	pollInterval := time.Duration(envNonNegInt("SUBAGENT_WAIT_POLL_MS", 2000)) * time.Millisecond
	stallCheckInterval := time.Duration(envNonNegInt("SUBAGENT_STALL_CHECK_MS", 30000)) * time.Millisecond
	rexUnreachableTimeout := time.Duration(envNonNegInt("SUBAGENT_REX_TIMEOUT_MS", 60000)) * time.Millisecond
	remoteReportPoll := time.Duration(envNonNegInt("SUBAGENT_REMOTE_REPORT_POLL_MS", 5000)) * time.Millisecond

	hasWorktree := false
	if rec.Host == "local" && opts.stallSeconds > 0 && rec.CWD != "" {
		if info, statErr := os.Stat(rec.CWD); statErr == nil && info.IsDir() {
			hasWorktree = true
		}
	}

	start := time.Now()
	lastRemotePoll := time.Time{}
	var finalCopySince time.Time
	var lastWorktreeChange time.Time
	lastStallWalk := start
	if hasWorktree {
		lastWorktreeChange = wait.LatestWorktreeChange(ctx, rec.CWD)
	}

	st := wait.State{
		StallSince:     start,
		LastChangeSeen: lastWorktreeChange,
	}
	cfg := wait.Config{
		Name:                  rec.Name,
		Window:                rec.Window,
		Report:                rec.Report,
		IdleTimeout:           time.Duration(opts.idleSeconds) * time.Second,
		StallTimeout:          time.Duration(opts.stallSeconds) * time.Second,
		RexUnreachableTimeout: rexUnreachableTimeout,
		HasWorktree:           hasWorktree,
	}

	for {
		now := time.Now()
		if rec.Host != "local" && rec.RemoteReport != "" && !reportNonEmpty(rec.Report) &&
			(lastRemotePoll.IsZero() || now.Sub(lastRemotePoll) >= remoteReportPoll) {
			lastRemotePoll = now
			_, _ = remote.CopyReport(ctx, rec.Host, rec.RemoteReport, rec.Report)
		}
		// Check Rex liveness before statting the report so a Subagent that writes
		// its report just before exiting is never observed as exited without one.
		process, _ := rexClient.Alive(ctx, rec.Host, rec.Block)
		obs := wait.Observation{
			Process:       process,
			ReportPresent: reportNonEmpty(rec.Report),
		}
		if !obs.ReportPresent {
			obs.ErrorLine = wait.HarnessErrorLine(rexClient.CaptureTail(ctx, rec.Host, rec.Block, wait.HarnessErrorLines))
			if hasWorktree && now.Sub(lastStallWalk) >= stallCheckInterval {
				lastWorktreeChange = wait.LatestWorktreeChange(ctx, rec.CWD)
				lastStallWalk = now
				obs.WorktreeChecked = true
				obs.LastWorktreeChange = lastWorktreeChange
			}
		} else {
			obs.InboxComplete = wait.QueryInboxComplete(ctx, rec.Caller, rec.Name, rec.Report)
			if !obs.InboxComplete && obs.Process != rex.StatusExited {
				obs.AgentIdle = wait.QueryAgentIdle(ctx, rec.Name)
			}
		}

		prevState := st
		dec, nextState := wait.Decide(now, obs, prevState, cfg)
		copyBlocked := false
		if !dec.Done {
			finalCopySince = time.Time{}
		}
		if dec.Done && rec.Host != "local" && rec.RemoteReport != "" {
			_, copyErr := remote.CopyReport(ctx, rec.Host, rec.RemoteReport, rec.Report)
			if copyErr != nil {
				if finalCopySince.IsZero() {
					finalCopySince = time.Now()
				}
				unreachableSince := finalCopySince
				if !nextState.RexUnreachableSince.IsZero() && nextState.RexUnreachableSince.Before(unreachableSince) {
					unreachableSince = nextState.RexUnreachableSince
				}
				if rexUnreachableTimeout > 0 && time.Since(unreachableSince) >= rexUnreachableTimeout {
					return fmt.Errorf("host %s unreachable while copying final report for %s (%s) after %s: %w",
						rec.Host, rec.Name, rec.Window, rexUnreachableTimeout, copyErr)
				}
				copyBlocked = true
			} else {
				finalCopySince = time.Time{}
				if !obs.ReportPresent && reportNonEmpty(rec.Report) {
					obs.ReportPresent = true
					dec, nextState = wait.Decide(now, obs, prevState, cfg)
				}
			}
		}
		st = nextState
		if dec.Done && !copyBlocked {
			if dec.Err != nil {
				return dec.Err
			}
			return json.NewEncoder(stdout).Encode(waitResult{
				Window:      rec.Window,
				Name:        rec.Name,
				Report:      rec.Report,
				Reason:      dec.Reason,
				EnvProblems: wait.EnvProblems(rec.Report),
				Line:        dec.Line,
			})
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func reportNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

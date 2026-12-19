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
	"syscall"
	"time"

	"subagent/internal/poll"
	"subagent/internal/recado"
	"subagent/internal/remote"
	"subagent/internal/rex"
	"subagent/internal/state"
	"subagent/internal/util"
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
				n, err := parseWaitSeconds(val)
				if errors.Is(err, errWaitSecondsTooLarge) {
					return opts, false, fmt.Errorf("wait: %s must be at most %d seconds, not %s", flag, maxWaitSeconds, val)
				}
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

const maxWaitSeconds = (1<<63 - 1) / 1_000_000_000

var errWaitSecondsTooLarge = errors.New("wait seconds too large")

func parseWaitSeconds(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("not digits")
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n > maxWaitSeconds {
		return 0, errWaitSecondsTooLarge
	}
	return int(n), nil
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
	ctx, stop := catchSignals(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	rexClient, err := rex.Find()
	if err != nil {
		return err
	}

	store := state.Open()
	rec, _, ok, err := store.Resolve(opts.target)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("unknown window or Subagent name: %s", opts.target)
	}
	if rec.Block == "" || rec.Name == "" || rec.Caller == "" || rec.Report == "" {
		return fmt.Errorf("incomplete window state for %s", rec.Window)
	}

	pollInterval := time.Duration(util.EnvInt("SUBAGENT_WAIT_POLL_MS", 2000, 0)) * time.Millisecond
	stallCheckInterval := time.Duration(util.EnvInt("SUBAGENT_STALL_CHECK_MS", 30000, 0)) * time.Millisecond
	rexUnreachableTimeout := time.Duration(util.EnvInt("SUBAGENT_REX_TIMEOUT_MS", 60000, 0)) * time.Millisecond
	remoteReportPoll := time.Duration(util.EnvInt("SUBAGENT_REMOTE_REPORT_POLL_MS", 5000, 0)) * time.Millisecond

	start := time.Now()
	st := wait.State{StallSince: start}
	watchWorktree := rec.Host == "local" && opts.stallSeconds > 0 && isDir(rec.CWD)
	if watchWorktree {
		st.LastWorktreeFingerprint = wait.WorktreeFingerprint(ctx, rec.CWD)
	}
	lastStallWalk := start
	cfg := wait.Config{
		Name:                  rec.Name,
		Window:                rec.Window,
		Report:                rec.Report,
		IdleTimeout:           time.Duration(opts.idleSeconds) * time.Second,
		StallTimeout:          time.Duration(opts.stallSeconds) * time.Second,
		RexUnreachableTimeout: rexUnreachableTimeout,
	}

	isRemote := rec.Host != "local"
	var remoteConn remote.Conn
	var remoteConnErr error
	remoteConnReady := false
	copyReport := func() error {
		if rec.RemoteReport == "" {
			return nil
		}
		if !remoteConnReady {
			remoteConn, remoteConnErr = remote.Connect(rec.Host)
			remoteConnReady = true
		}
		if remoteConnErr != nil {
			return remoteConnErr
		}
		_, err := remoteConn.CopyReport(ctx, rec.RemoteReport, rec.Report)
		return err
	}
	var lastRemotePoll, copyFailingSince time.Time
	var copyFailingErr error
	finalCopied := !isRemote
	for {
		now := time.Now()
		var copyErr error
		copyTried := false
		if isRemote && rec.RemoteReport != "" && !reportNonEmpty(rec.Report) &&
			now.Sub(lastRemotePoll) >= remoteReportPoll {
			lastRemotePoll = now
			copyTried = true
			copyErr = copyReport()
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
			if watchWorktree && now.Sub(lastStallWalk) >= stallCheckInterval {
				lastStallWalk = now
				obs.WorktreeChecked = true
				obs.LastWorktreeFingerprint = wait.WorktreeFingerprint(ctx, rec.CWD)
			}
		} else {
			obs.InboxComplete = recado.Completed(ctx, rec.Caller, rec.Name, rec.Report)
			if !obs.InboxComplete && obs.Process != rex.StatusExited {
				obs.AgentIdle = recado.Idle(ctx, rec.Name, rec.Host)
			}
		}

		var dec wait.Decision
		dec, st = wait.Decide(now, obs, st, cfg)
		switch {
		case !dec.Done:
			finalCopied = !isRemote
			if reportNonEmpty(rec.Report) {
				copyFailingSince = time.Time{}
				copyFailingErr = nil
			}
		case !finalCopied:
			// The local copy may be partial: fetch the final report, then look again.
			copyTried = true
			copyErr = copyReport()
			if copyErr == nil {
				finalCopied = true
				copyFailingSince = time.Time{}
				copyFailingErr = nil
				continue
			}
		case dec.Err != nil:
			return dec.Err
		default:
			return json.NewEncoder(stdout).Encode(waitResult{
				Window:      rec.Window,
				Name:        rec.Name,
				Report:      rec.Report,
				Reason:      dec.Reason,
				EnvProblems: wait.EnvProblems(rec.Report),
				Line:        dec.Line,
			})
		}

		if copyTried {
			if copyErr == nil {
				copyFailingSince = time.Time{}
				copyFailingErr = nil
			} else {
				copyFailingErr = copyErr
				if copyFailingSince.IsZero() {
					copyFailingSince = now
					if !st.RexUnreachableSince.IsZero() {
						copyFailingSince = st.RexUnreachableSince
					}
				}
			}
		}
		if !copyFailingSince.IsZero() && rexUnreachableTimeout > 0 &&
			now.Sub(copyFailingSince) >= rexUnreachableTimeout {
			return fmt.Errorf("host %s unreachable while copying report for %s (%s) after %s: %w",
				rec.Host, rec.Name, rec.Window, rexUnreachableTimeout, copyFailingErr)
		}

		// The decision loop does not fit poll.Poll: each turn reads fresh
		// observations and may repeat at once, so only the interval wait is shared.
		poll.Poll(ctx, pollInterval, 1, func() bool { return false })
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func reportNonEmpty(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

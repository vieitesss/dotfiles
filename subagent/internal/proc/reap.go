package proc

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"subagent/internal/poll"
	"subagent/internal/util"
)

const (
	defaultReapGraceMS = 3000
	defaultReapPollMS  = 200
)

// Candidate identifies a process snapshotted from a window's tree or group,
// together with its start time for PID-reuse verification.
type Candidate struct {
	PID       int
	StartTime string
}

type pidInfo struct {
	Zombie    bool
	StartTime string
	Command   string
}

// ReapTimingsFromEnv returns the reap grace and poll durations from
// SUBAGENT_REAP_GRACE_MS (default 3000) and SUBAGENT_REAP_POLL_MS (default 200).
func ReapTimingsFromEnv() (grace, poll time.Duration) {
	grace = time.Duration(util.EnvInt("SUBAGENT_REAP_GRACE_MS", defaultReapGraceMS, 0)) * time.Millisecond
	poll = time.Duration(util.EnvInt("SUBAGENT_REAP_POLL_MS", defaultReapPollMS, 1)) * time.Millisecond
	return grace, poll
}

// SnapshotTree snapshots all processes belonging to rootPID's process tree or
// group/session (excluding our own process, ancestors, and their groups/sessions).
func SnapshotTree(ctx context.Context, rootPID int) ([]Candidate, bool) {
	if rootPID <= 0 {
		return nil, false
	}
	useSession := runtime.GOOS == "linux"
	cols := "pid=,ppid=,pgid=,rss=,lstart="
	if useSession {
		cols = "pid=,ppid=,pgid=,sess=,rss=,lstart="
	}
	cmd := exec.CommandContext(ctx, "ps", "-axo", cols)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var candidates []Candidate
	for _, p := range SelectTree(ParsePS(string(out), useSession), rootPID, os.Getpid()) {
		if p.StartTime != "" {
			candidates = append(candidates, Candidate{PID: p.PID, StartTime: p.StartTime})
		}
	}
	return candidates, true
}

// Reap stops leftover candidate processes whose current working directory is
// inside boundary: SIGINT, wait grace polling at poll, then SIGTERM to those
// still inside boundary. Start times are verified before every signal so a
// reused PID is never signalled.
func Reap(ctx context.Context, boundary string, candidates []Candidate, grace, poll time.Duration, errOut io.Writer) error {
	if len(candidates) == 0 {
		fmt.Fprintf(errOut, "[subagent] no processes of this window left in %s\n", boundary)
		return nil
	}

	inside, err := cwdPIDs(boundary, candidatePIDs(candidates))
	if err != nil {
		return err
	}

	var matched []Candidate
	for _, c := range candidates {
		if inside[c.PID] {
			matched = append(matched, c)
		}
	}
	if len(matched) == 0 {
		fmt.Fprintf(errOut, "[subagent] no processes of this window left in %s\n", boundary)
		return nil
	}

	reused := make(map[int]bool)
	left := make(map[int]bool)

	statusBeforeINT := inspectPIDs(candidatePIDs(matched))
	cmds := make(map[int]string, len(matched))
	var signalled []Candidate
	for _, c := range matched {
		cmds[c.PID] = statusBeforeINT[c.PID].Command
		if checkSameProcess(c, statusBeforeINT, reused, errOut) {
			_ = syscall.Kill(c.PID, syscall.SIGINT)
			signalled = append(signalled, c)
		}
	}

	live := waitExit(ctx, signalled, grace, poll)
	var here []Candidate
	if len(live) > 0 {
		stillInside, err := cwdPIDs(boundary, candidatePIDs(live))
		if err != nil {
			return err
		}
		statusBeforeTERM := inspectPIDs(candidatePIDs(live))
		for _, c := range live {
			if !checkSameProcess(c, statusBeforeTERM, reused, errOut) {
				continue
			}
			if stillInside[c.PID] {
				here = append(here, c)
			} else {
				left[c.PID] = true
				fmt.Fprintf(errOut, "[subagent] pid %d left %s; not terminating it\n", c.PID, boundary)
			}
		}
	}

	if len(here) > 0 {
		for _, c := range here {
			_ = syscall.Kill(c.PID, syscall.SIGTERM)
		}
		waitExit(ctx, here, grace, poll)
	}

	finalStatus := inspectPIDs(candidatePIDs(matched))
	for _, c := range matched {
		if left[c.PID] || reused[c.PID] {
			continue
		}
		st, ok := finalStatus[c.PID]
		if ok && !st.Zombie && st.StartTime == c.StartTime {
			fmt.Fprintf(errOut, "[subagent] pid %d survived SIGTERM (%s)\n", c.PID, cmds[c.PID])
		} else {
			fmt.Fprintf(errOut, "[subagent] stopped pid %d (%s)\n", c.PID, cmds[c.PID])
		}
	}
	return nil
}

func checkSameProcess(c Candidate, statuses map[int]pidInfo, reused map[int]bool, errOut io.Writer) bool {
	st, ok := statuses[c.PID]
	if !ok || st.Zombie {
		return false
	}
	if st.StartTime != c.StartTime {
		reused[c.PID] = true
		fmt.Fprintf(errOut, "[subagent] pid %d start time changed; not signalling it\n", c.PID)
		return false
	}
	return true
}

func waitExit(ctx context.Context, candidates []Candidate, grace, interval time.Duration) []Candidate {
	if len(candidates) == 0 {
		return nil
	}
	graceCtx, cancel := context.WithTimeout(ctx, grace)
	defer cancel()
	var live []Candidate
	check := func() bool {
		status := inspectPIDs(candidatePIDs(candidates))
		live = nil
		for _, c := range candidates {
			if st, ok := status[c.PID]; ok && !st.Zombie && st.StartTime == c.StartTime {
				live = append(live, c)
			}
		}
		return len(live) == 0
	}
	limit := 1
	if interval > 0 {
		limit = int(grace/interval) + 1
	}
	if poll.Poll(graceCtx, interval, limit, check) {
		return nil
	}
	if ctx.Err() != nil {
		return live
	}
	if grace > 0 {
		check()
	}
	return live
}

func inspectPIDs(pids []int) map[int]pidInfo {
	infos := make(map[int]pidInfo, len(pids))
	if len(pids) == 0 {
		return infos
	}
	cmd := exec.Command("ps", "-o", "pid=,state=,lstart=,command=", "-p", joinPIDs(pids))
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	for _, line := range strings.Split(strings.TrimRight(string(out), "\r\n"), "\n") {
		// PID, STATE, five lstart tokens (Day Mon DD HH:MM:SS YYYY), then COMMAND.
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		command := []rune(strings.Join(fields[7:], " "))
		infos[pid] = pidInfo{
			Zombie:    strings.HasPrefix(fields[1], "Z"),
			StartTime: strings.Join(fields[2:7], " "),
			Command:   string(command[:min(len(command), 70)]),
		}
	}
	return infos
}

func pathInsideDir(path, dir string) bool {
	if dir == "" {
		return false
	}
	if dir == "/" {
		return strings.HasPrefix(path, "/")
	}
	dir = strings.TrimRight(dir, "/")
	return path == dir || strings.HasPrefix(path, dir+"/")
}

func candidatePIDs(candidates []Candidate) []int {
	pids := make([]int, len(candidates))
	for i, c := range candidates {
		pids[i] = c.PID
	}
	return pids
}

func joinPIDs(pids []int) string {
	parts := make([]string, len(pids))
	for i, pid := range pids {
		parts[i] = strconv.Itoa(pid)
	}
	return strings.Join(parts, ",")
}

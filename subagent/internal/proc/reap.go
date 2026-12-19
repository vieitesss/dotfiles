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
	grace = time.Duration(parseEnvInt("SUBAGENT_REAP_GRACE_MS", defaultReapGraceMS, 0)) * time.Millisecond
	poll = time.Duration(parseEnvInt("SUBAGENT_REAP_POLL_MS", defaultReapPollMS, 1)) * time.Millisecond
	return grace, poll
}

func parseEnvInt(name string, defVal, minVal int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < minVal {
		return defVal
	}
	return v
}

// SnapshotTree snapshots all processes belonging to rootPID's process tree or
// group/session (excluding our own process, ancestors, and their groups/sessions).
func SnapshotTree(ctx context.Context, rootPID int) ([]Candidate, bool) {
	if rootPID <= 0 {
		return nil, false
	}
	useSession := runtime.GOOS == "linux"
	cols := "pid=,ppid=,pgid=,lstart="
	if useSession {
		cols = "pid=,ppid=,pgid=,sess=,lstart="
	}
	cmd := exec.CommandContext(ctx, "ps", "-axo", cols)
	cmd.Env = envWithLCAllC()
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}

	procs, startTimes := parseSnapshotPS(string(out), useSession)
	selected := SelectTree(procs, rootPID, os.Getpid())
	candidates := make([]Candidate, 0, len(selected))
	for _, p := range selected {
		st := startTimes[p.PID]
		if st == "" {
			continue
		}
		candidates = append(candidates, Candidate{PID: p.PID, StartTime: st})
	}
	return candidates, true
}

func parseSnapshotPS(raw string, withSession bool) ([]Process, map[int]string) {
	minFields := 4
	if withSession {
		minFields = 5
	}
	var procs []Process
	starts := make(map[int]string)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < minFields {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid := parseNonNegInt(fields[1])
		pgid := parseNonNegInt(fields[2])
		var sess int
		startIdx := 3
		if withSession {
			sess = parseNonNegInt(fields[3])
			startIdx = 4
		}
		lstart := strings.Join(fields[startIdx:], " ")
		procs = append(procs, Process{
			PID:  pid,
			PPID: ppid,
			PGID: pgid,
			Sess: sess,
		})
		if lstart != "" {
			starts[pid] = lstart
		}
	}
	return procs, starts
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
	cmd.Env = envWithLCAllC()
	out, _ := cmd.Output()
	for _, line := range strings.Split(strings.TrimRight(string(out), "\r\n"), "\n") {
		pid, state, lstart, cmdStr, ok := parseInspectLine(line)
		if !ok {
			continue
		}
		infos[pid] = pidInfo{
			Zombie:    strings.HasPrefix(state, "Z"),
			StartTime: lstart,
			Command:   cmdStr,
		}
	}
	return infos
}

func parseInspectLine(line string) (pid int, state, lstart, cmdStr string, ok bool) {
	// Fields are: PID, STATE, 5 lstart tokens (Day Mon DD HH:MM:SS YYYY), then COMMAND.
	pos := skipSpaces(line, 0)
	pidStr, next := nextToken(line, pos)
	if pidStr == "" {
		return 0, "", "", "", false
	}
	p, err := strconv.Atoi(pidStr)
	if err != nil || p <= 0 {
		return 0, "", "", "", false
	}
	pos = skipSpaces(line, next)
	state, next = nextToken(line, pos)
	if state == "" {
		return 0, "", "", "", false
	}
	var startParts [5]string
	for i := 0; i < 5; i++ {
		pos = skipSpaces(line, next)
		tok, n := nextToken(line, pos)
		if tok == "" {
			return 0, "", "", "", false
		}
		startParts[i] = tok
		next = n
	}
	lstart = strings.Join(startParts[:], " ")
	pos = skipSpaces(line, next)
	if pos < len(line) {
		cmdStr = line[pos:]
		runes := []rune(cmdStr)
		if len(runes) > 70 {
			cmdStr = string(runes[:70])
		}
	}
	return p, state, lstart, cmdStr, true
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func nextToken(s string, i int) (string, int) {
	j := i
	for j < len(s) && s[j] != ' ' && s[j] != '\t' {
		j++
	}
	return s[i:j], j
}

func envWithLCAllC() []string {
	base := os.Environ()
	env := make([]string, 0, len(base)+1)
	for _, e := range base {
		if !strings.HasPrefix(e, "LC_ALL=") {
			env = append(env, e)
		}
	}
	return append(env, "LC_ALL=C")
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

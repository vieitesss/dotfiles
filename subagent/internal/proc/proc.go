// Package proc parses process tables, selects process trees, and reaps leftover processes.
package proc

import (
	"strconv"
	"strings"
)

// Process represents one row from ps.
type Process struct {
	PID       int
	PPID      int
	PGID      int
	Sess      int
	RSSKB     int64
	StartTime string
}

// ParsePS parses output from `ps -axo pid=,ppid=,pgid=,sess=,rss=` (when withSession is true)
// or `ps -axo pid=,ppid=,pgid=,rss=` (when withSession is false).
// A trailing lstart= column, when present, becomes StartTime.
func ParsePS(raw string, withSession bool) []Process {
	var procs []Process
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		sess := 0
		if withSession && len(fields) > 3 {
			sess = parseNonNegInt(fields[3])
			fields = append(fields[:3], fields[4:]...)
		}
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		procs = append(procs, Process{
			PID:       pid,
			PPID:      parseNonNegInt(fields[1]),
			PGID:      parseNonNegInt(fields[2]),
			Sess:      sess,
			RSSKB:     parseNonNegInt64(fields[3]),
			StartTime: strings.Join(fields[4:], " "),
		})
	}
	return procs
}

// SelectTree returns processes in procs belonging to rootPID's process tree:
// rootPID, its descendants, and any same-pgid or same-session peers,
// excluding selfPID, its ancestors, and their process groups/sessions.
func SelectTree(procs []Process, rootPID, selfPID int) []Process {
	if rootPID <= 0 || len(procs) == 0 {
		return nil
	}

	byPID := make(map[int]Process, len(procs))
	children := make(map[int][]int)
	for _, p := range procs {
		if _, exists := byPID[p.PID]; !exists {
			byPID[p.PID] = p
		}
		children[p.PPID] = append(children[p.PPID], p.PID)
	}

	if _, ok := byPID[rootPID]; !ok {
		return nil
	}

	kept := make(map[int]bool)
	for p := selfPID; p > 1; {
		proc, ok := byPID[p]
		if !ok || kept[p] {
			break
		}
		kept[p] = true
		p = proc.PPID
	}

	blockedPGID := map[int]bool{0: true, 1: true}
	blockedSess := map[int]bool{0: true, 1: true}
	for pid := range kept {
		proc := byPID[pid]
		if proc.PGID > 0 {
			blockedPGID[proc.PGID] = true
		}
		if proc.Sess > 0 {
			blockedSess[proc.Sess] = true
		}
	}

	seen := map[int]bool{rootPID: true}
	stack := []int{rootPID}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, child := range children[cur] {
			if !seen[child] {
				seen[child] = true
				stack = append(stack, child)
			}
		}
	}

	targetPGID := make(map[int]bool)
	targetSess := make(map[int]bool)
	for pid := range seen {
		proc := byPID[pid]
		if proc.PGID > 0 && !blockedPGID[proc.PGID] {
			targetPGID[proc.PGID] = true
		}
		if proc.Sess > 0 && !blockedSess[proc.Sess] {
			targetSess[proc.Sess] = true
		}
	}

	var selected []Process
	for _, proc := range procs {
		if kept[proc.PID] {
			continue
		}
		if seen[proc.PID] || targetPGID[proc.PGID] || targetSess[proc.Sess] {
			selected = append(selected, proc)
		}
	}
	return selected
}

// TotalRSSKB sums RSSKB across procs.
func TotalRSSKB(procs []Process) int64 {
	var total int64
	for _, p := range procs {
		total += p.RSSKB
	}
	return total
}

func parseNonNegInt(s string) int {
	v, err := strconv.Atoi(s)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

func parseNonNegInt64(s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

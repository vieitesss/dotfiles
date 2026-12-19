// Package proc provides pure process-table parsing and process-tree selection.
package proc

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Process represents one row from ps.
type Process struct {
	PID   int
	PPID  int
	PGID  int
	Sess  int
	RSSKB int64
}

// ParsePS parses output from `ps -axo pid=,ppid=,pgid=,sess=,rss=` (when withSession is true)
// or `ps -axo pid=,ppid=,pgid=,rss=` (when withSession is false). The trailing rss column
// is optional so callers that only need PIDs can omit it.
func ParsePS(raw string, withSession bool) []Process {
	minCols := 3
	if withSession {
		minCols = 4
	}

	var procs []Process
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < minCols {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		ppid := parseNonNegInt(fields[1])
		pgid := parseNonNegInt(fields[2])

		var sess int
		var rss int64
		if withSession {
			sess = parseNonNegInt(fields[3])
			if len(fields) >= 5 {
				rss = parseNonNegInt64(fields[4])
			}
		} else if len(fields) >= 4 {
			rss = parseNonNegInt64(fields[3])
		}

		procs = append(procs, Process{
			PID:   pid,
			PPID:  ppid,
			PGID:  pgid,
			Sess:  sess,
			RSSKB: rss,
		})
	}
	return procs
}

// SelectTree returns processes in procs belonging to rootPID's process tree:
// rootPID, its descendants, and any same-pgid or (when useSession) same-session peers,
// excluding selfPID, its ancestors, and their process groups/sessions.
func SelectTree(procs []Process, rootPID, selfPID int, useSession bool) []Process {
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
	p := selfPID
	for steps := 0; p > 1 && steps < 10000; steps++ {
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
		if useSession && proc.Sess > 0 {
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
		if useSession && proc.Sess > 0 && !blockedSess[proc.Sess] {
			targetSess[proc.Sess] = true
		}
	}

	var selected []Process
	for _, proc := range procs {
		if kept[proc.PID] {
			continue
		}
		if seen[proc.PID] || targetPGID[proc.PGID] || (useSession && targetSess[proc.Sess]) {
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

// ParseRexChildPID extracts child.pid from `rex block call -b <id> process` JSON
// only when it is a positive integer.
func ParseRexChildPID(raw []byte) (int, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return 0, false
	}
	var payload struct {
		Child *struct {
			PID *int `json:"pid"`
		} `json:"child"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return 0, false
	}
	if payload.Child == nil || payload.Child.PID == nil || *payload.Child.PID <= 0 {
		return 0, false
	}
	return *payload.Child.PID, true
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

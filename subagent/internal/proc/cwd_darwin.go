//go:build !linux

package proc

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func cwdPIDs(dir string, pids []int) (map[int]bool, error) {
	inside := make(map[int]bool)
	if len(pids) == 0 || dir == "" {
		return inside, nil
	}
	lsofBin, err := findLsof()
	if err != nil {
		return nil, err
	}
	pidArgs := make([]string, len(pids))
	for i, pid := range pids {
		pidArgs[i] = strconv.Itoa(pid)
	}
	cmd := exec.Command(lsofBin, "-a", "-d", "cwd", "-Fpn", "-p", strings.Join(pidArgs, ","))
	out, err := cmd.Output()
	// lsof exits 1 when any requested pid has already exited or has no cwd match,
	// while still emitting matching records for the remaining pids on stdout.
	if err != nil && len(out) == 0 {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return nil, err
		}
	}
	return parseLsofCWD(string(out), dir), nil
}

func findLsof() (string, error) {
	if p, err := exec.LookPath("lsof"); err == nil {
		return p, nil
	}
	if _, err := os.Stat("/usr/sbin/lsof"); err == nil {
		return "/usr/sbin/lsof", nil
	}
	return "", errors.New("lsof not found")
}

// parseLsofCWD matches lsof -Fpn output against dir encoded using lsof's escape rules.
func parseLsofCWD(raw, dir string) map[int]bool {
	encodedDir := encodeLsofPath(dir)
	inside := make(map[int]bool)
	curPID := 0
	for _, line := range strings.Split(raw, "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, err := strconv.Atoi(line[1:])
			if err != nil || pid <= 0 {
				curPID = 0
				continue
			}
			curPID = pid
		case 'n':
			if curPID > 0 && pathInsideDir(line[1:], encodedDir) {
				inside[curPID] = true
			}
		}
	}
	return inside
}

func encodeLsofPath(dir string) string {
	var b strings.Builder
	b.Grow(len(dir))
	for i := 0; i < len(dir); i++ {
		switch dir[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			b.WriteByte(dir[i])
		}
	}
	return b.String()
}

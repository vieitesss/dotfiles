//go:build linux

package proc

import (
	"fmt"
	"os"
	"strings"
)

func cwdPIDs(dir string, pids []int) (map[int]bool, error) {
	inside := make(map[int]bool)
	if len(pids) == 0 || dir == "" {
		return inside, nil
	}
	for _, pid := range pids {
		target, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
		if err != nil {
			continue
		}
		target = strings.TrimSuffix(target, " (deleted)")
		if pathInsideDir(target, dir) {
			inside[pid] = true
		}
	}
	return inside, nil
}

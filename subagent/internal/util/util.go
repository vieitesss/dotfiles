// Package util holds small helpers shared across Subagent packages.
package util

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PhysicalDir returns dir with symlinks resolved, or cleaned when resolution fails.
func PhysicalDir(dir string) string {
	if phys, err := filepath.EvalSymlinks(dir); err == nil {
		return phys
	}
	return filepath.Clean(dir)
}

// FirstNonEmptyLine returns the first line of s with non-whitespace content, trimmed.
func FirstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// EnvInt reads an integer from the environment, returning def when unset, invalid, or below min.
func EnvInt(name string, def, min int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min {
		return def
	}
	return v
}

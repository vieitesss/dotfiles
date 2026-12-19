package wait

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// HarnessErrorLines is the number of trailing screen lines inspected for harness errors.
const HarnessErrorLines = 20

var harnessErrorPattern = regexp.MustCompile(
	`(?i)^[[:space:]]*(quota (has been exceeded|exceeded|exhausted)|do you trust (this folder|the files in this folder)|(error|api error)[: ].*(quota|rate.?limit|usage limit|insufficient_quota|overloaded|network error|fetch failed|econnreset|etimedout|server error|service unavailable|invalid api key|unauthori[sz]ed|forbidden))`,
)

// HarnessErrorLine returns the first matching harness error line within the last
// HarnessErrorLines lines of screenText, or empty string when none matches.
func HarnessErrorLine(screenText string) string {
	trimmed := strings.TrimRight(screenText, "\n")
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) > HarnessErrorLines {
		lines = lines[len(lines)-HarnessErrorLines:]
	}
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if harnessErrorPattern.MatchString(line) {
			return line
		}
	}
	return ""
}

// EnvProblems counts non-empty problem lines under the "## Environment problems"
// heading in reportPath, returning 0 if the file is unreadable or the heading is absent.
func EnvProblems(reportPath string) int {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return 0
	}
	return CountEnvProblems(string(data))
}

// CountEnvProblems counts non-empty problem lines under "## Environment problems".
func CountEnvProblems(content string) int {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	count := 0
	inside := false
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			inside = strings.EqualFold(strings.TrimSpace(line[3:]), "environment problems")
			continue
		}
		if !inside {
			continue
		}
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "```") {
			continue
		}
		text = strings.TrimLeft(text, "-*>")
		text = strings.TrimSpace(text)
		text = strings.Trim(text, "_*")
		text = strings.TrimRight(text, ".!:;,")
		text = strings.TrimSpace(text)
		text = strings.ToLower(text)
		if text != "" && text != "none" && text != "none found" && text != "no problems" {
			count++
		}
	}
	return count
}

// QueryInboxComplete checks `recado inbox --as <caller> --json` for a completion
// message from name or referencing report.
func QueryInboxComplete(ctx context.Context, caller, name, report string) bool {
	out, err := exec.CommandContext(ctx, "recado", "inbox", "--as", caller, "--json").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return InboxComplete(out, name, report)
}

// InboxComplete reports whether JSON output from `recado inbox` contains a
// completion message from name or for report.
func InboxComplete(raw []byte, name, report string) bool {
	items, ok := decodeJSONList(raw, "messages")
	if !ok {
		return false
	}
	for _, m := range items {
		sender := stringField(m, "from")
		if sender == "" {
			sender = stringField(m, "sender")
		}
		fromName := stringField(m, "from_name")
		if !(sender == name || strings.HasSuffix(sender, "/"+name) || fromName == name) {
			continue
		}
		if stringField(m, "kind") == "complete" {
			return true
		}
		if meta, ok := m["meta"].(map[string]any); ok {
			if report != "" && stringField(meta, "report") == report {
				return true
			}
		}
	}
	return false
}

// QueryAgentIdle checks `recado agents --json` for whether name's state is "idle".
func QueryAgentIdle(ctx context.Context, name string) bool {
	out, err := exec.CommandContext(ctx, "recado", "agents", "--json").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return AgentIdle(out, name)
}

// AgentIdle reports whether JSON output from `recado agents` marks name as idle.
func AgentIdle(raw []byte, name string) bool {
	items, ok := decodeJSONList(raw, "agents")
	if !ok {
		return false
	}
	for _, a := range items {
		addr := stringField(a, "address")
		aname := stringField(a, "name")
		if (aname == name || addr == name || strings.HasSuffix(addr, "/"+name)) && stringField(a, "state") == "idle" {
			return true
		}
	}
	return false
}

func decodeJSONList(raw []byte, wrapperKey string) ([]map[string]any, bool) {
	var top any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, false
	}
	var list []any
	switch v := top.(type) {
	case map[string]any:
		arr, _ := v[wrapperKey].([]any)
		list = arr
	case []any:
		list = v
	default:
		return nil, false
	}
	items := make([]map[string]any, 0, len(list))
	for _, elem := range list {
		if m, ok := elem.(map[string]any); ok {
			items = append(items, m)
		}
	}
	return items, true
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if ok {
		return s
	}
	return ""
}

// LatestWorktreeChange returns the newest modification time among non-ignored
// files in worktree (skipping .git, node_modules, and gitignored files).
// When worktree is not a git repository, it walks worktree skipping .git and
// node_modules. Files deleted mid-walk are ignored.
func LatestWorktreeChange(ctx context.Context, worktree string) time.Time {
	if worktree == "" {
		return time.Time{}
	}
	if maxTime, ok := latestGitWorktreeChange(ctx, worktree); ok {
		return maxTime
	}
	return latestWalkDirChange(worktree)
}

func latestGitWorktreeChange(ctx context.Context, worktree string) (time.Time, bool) {
	cmd := exec.CommandContext(
		ctx,
		"git", "-C", worktree,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard",
		"--", ".", ":(exclude,glob)node_modules/**", ":(exclude,glob)**/node_modules/**",
	)
	out, err := cmd.Output()
	if err != nil {
		return time.Time{}, false
	}
	var maxTime time.Time
	for _, rawRel := range bytes.Split(out, []byte{0}) {
		if len(rawRel) == 0 {
			continue
		}
		rel := string(rawRel)
		if hasSkippedComponent(rel) {
			continue
		}
		info, err := os.Lstat(filepath.Join(worktree, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		if info.IsDir() {
			continue
		}
		if mt := info.ModTime(); mt.After(maxTime) {
			maxTime = mt
		}
	}
	return maxTime, true
}

func latestWalkDirChange(worktree string) time.Time {
	var maxTime time.Time
	_ = filepath.WalkDir(worktree, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) || errors.Is(walkErr, os.ErrPermission) {
				return nil
			}
			return nil
		}
		if path == worktree {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil
		}
		if mt := info.ModTime(); mt.After(maxTime) {
			maxTime = mt
		}
		return nil
	})
	return maxTime
}

func hasSkippedComponent(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".git" || part == "node_modules" {
			return true
		}
	}
	return false
}

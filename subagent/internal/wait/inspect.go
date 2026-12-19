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

type inboxResponse struct {
	Messages []struct {
		Envelope struct {
			From string `json:"from"`
			Kind string `json:"kind"`
			Meta struct {
				Report string `json:"report"`
			} `json:"meta"`
		} `json:"envelope"`
	} `json:"messages"`
}

type agentsResponse struct {
	Agents []struct {
		ID      string `json:"id"`
		Address string `json:"address"`
		Name    string `json:"name"`
		State   string `json:"state"`
	} `json:"agents"`
}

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
	return countEnvProblems(string(data))
}

func countEnvProblems(content string) int {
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

// inboxCaller converts a recorded remote caller address to the local inbox
// address recado accepts for --as.
func inboxCaller(caller string) string {
	rest, ok := strings.CutPrefix(caller, "recado+upstream://")
	if !ok {
		return caller
	}
	if _, id, ok := strings.Cut(rest, "/"); ok && id != "" {
		return "recado://local/" + id
	}
	return caller
}

// QueryInboxComplete checks `recado inbox --peek --as <caller> --json` for a
// completion message from name or referencing report without claiming messages.
func QueryInboxComplete(ctx context.Context, caller, name, report string) bool {
	out, err := exec.CommandContext(ctx, "recado", "inbox", "--peek", "--as", inboxCaller(caller), "--json").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return inboxComplete(out, name, report)
}

func inboxComplete(raw []byte, name, report string) bool {
	var resp inboxResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false
	}
	for _, msg := range resp.Messages {
		from := msg.Envelope.From
		if from != name && !strings.HasSuffix(from, "/"+name) {
			continue
		}
		if msg.Envelope.Kind == "complete" || (report != "" && msg.Envelope.Meta.Report == report) {
			return true
		}
	}
	return false
}

// QueryAgentIdle checks `recado agents --json` for whether name's state is "idle".
func QueryAgentIdle(ctx context.Context, name, host string) bool {
	args := []string{"agents", "--json"}
	if host != "" && host != "local" {
		args = append(args, "--machine", host)
	}
	out, err := exec.CommandContext(ctx, "recado", args...).Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return agentIdle(out, name)
}

func agentIdle(raw []byte, name string) bool {
	var resp agentsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false
	}
	for _, a := range resp.Agents {
		if (a.Name == name || a.ID == name || a.Address == name || strings.HasSuffix(a.Address, "/"+name)) && a.State == "idle" {
			return true
		}
	}
	return false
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

package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"subagent/internal/machines"
	"subagent/internal/shell"
	"subagent/internal/ssh"
)

// SSHTarget validates host against machines.toml and returns its ssh target.
func SSHTarget(host string) (string, error) {
	if _, err := exec.LookPath("ssh"); err != nil {
		return "", fmt.Errorf("ssh is not on PATH; %s needs ssh", host)
	}
	hosts, err := machines.Load()
	if err != nil {
		return "", err
	}
	h, ok := machines.Find(hosts, host)
	if !ok {
		return "", fmt.Errorf("unknown host: %s (not a recado ssh machine in machines.toml)", host)
	}
	if h.Kind != "ssh" {
		kind := h.Kind
		if kind == "" {
			kind = "unset"
		}
		return "", fmt.Errorf("host %s is not an ssh machine in recado machines.toml (kind: %s)", host, kind)
	}
	if h.Target == "" || strings.HasPrefix(h.Target, "-") {
		target := h.Target
		if target == "" {
			target = "<empty>"
		}
		return "", fmt.Errorf("host %s has an unusable ssh target: %s", host, target)
	}
	return h.Target, nil
}

// CopyReport copies a non-empty remote report to localPath through a temporary
// file and a rename. It reports false without error when the remote report is
// missing or empty.
func CopyReport(ctx context.Context, host, remotePath, localPath string) (bool, error) {
	if remotePath == "" || localPath == "" {
		return false, nil
	}
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return false, err
	}
	script := buildRemoteScript([]string{remotePath},
		`if [ ! -f "$1" ]; then exit 3; fi; cat "$1"`)
	cmd, err := ssh.Command(ctx, sshTarget, script)
	if err != nil {
		return false, err
	}
	reportDir := filepath.Dir(localPath)
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return false, fmt.Errorf("cannot create report directory %s: %w", reportDir, err)
	}
	// Keep the temporary file beside the destination for a same-filesystem
	// rename, and avoid a .md suffix so report watchers ignore it.
	tmp, err := os.CreateTemp(reportDir, ".subagent-report-*")
	if err != nil {
		return false, fmt.Errorf("cannot create a temporary report file in %s: %w", reportDir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var errBuf bytes.Buffer
	cmd.Stdout = tmp
	cmd.Stderr = &errBuf
	configureGroupCancel(cmd)
	runErr := cmd.Run()
	closeErr := tmp.Close()
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 3 {
			return false, nil
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return false, fmt.Errorf("ssh %s failed while copying %s: %s", host, remotePath, msg)
		}
		return false, fmt.Errorf("ssh %s failed while copying %s: %w", host, remotePath, runErr)
	}
	if closeErr != nil {
		return false, fmt.Errorf("cannot close temporary report: %w", closeErr)
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		return false, fmt.Errorf("cannot inspect temporary report: %w", err)
	}
	if info.Size() == 0 {
		return false, nil
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		return false, fmt.Errorf("cannot write report to %s: %w", localPath, err)
	}
	cleanup = false
	return true, nil
}

// WorktreeInfoResult is the remote worktree state read on a Host.
type WorktreeInfoResult struct {
	Status string
	Repo   string
	Tip    string
	Head   string
}

// WorktreeInfo reports whether wt is a git worktree, its main repo, the
// commit at branch and the worktree HEAD commit. Status is ok, wt-missing,
// not-git or no-branch. repoHint lets wt-missing still report the branch tip.
func WorktreeInfo(ctx context.Context, host, repoHint, wt, branch string) (WorktreeInfoResult, error) {
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return WorktreeInfoResult{}, err
	}
	out, err := runRemoteScript(ctx, sshTarget, nil, []string{repoHint, wt, branch}, `if [ ! -d "$2" ]; then
  tip=
  if [ -n "$1" ]; then tip=$(git -C "$1" rev-parse --verify "refs/heads/$3^{commit}" 2>/dev/null) || tip=; fi
  printf 'wt-missing\n%s\n%s\n\n' "$1" "$tip"
  exit 0
fi
common=$(git -C "$2" rev-parse --git-common-dir 2>/dev/null) || { printf 'not-git\n\n\n\n'; exit 0; }
case $common in /*) ;; *) common="$2/$common" ;; esac
repo=$(CDPATH='' cd "$common/.." 2>/dev/null && pwd -P) || { printf 'not-git\n\n\n\n'; exit 0; }
head=$(git -C "$2" rev-parse --verify "HEAD^{commit}" 2>/dev/null) || head=
tip=$(git -C "$2" rev-parse --verify "refs/heads/$3^{commit}" 2>/dev/null) || tip=
if [ -z "$tip" ]; then printf 'no-branch\n%s\n\n%s\n' "$repo" "$head"; exit 0; fi
printf 'ok\n%s\n%s\n%s\n' "$repo" "$tip" "$head"`)
	if err != nil {
		return WorktreeInfoResult{}, err
	}
	trimmed := strings.TrimSuffix(out, "\n")
	lines := strings.Split(trimmed, "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	for len(lines) < 4 {
		lines = append(lines, "")
	}
	return WorktreeInfoResult{Status: lines[0], Repo: lines[1], Tip: lines[2], Head: lines[3]}, nil
}

// DirtyWorktree returns the porcelain status lines of a remote worktree.
func DirtyWorktree(ctx context.Context, host, wt string) ([]string, error) {
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return nil, err
	}
	out, err := runRemoteScript(ctx, sshTarget, nil, []string{wt}, `git -C "$1" status --porcelain --untracked-files=normal`)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line != "" {
			lines = append(lines, strings.TrimSuffix(line, "\r"))
		}
	}
	return lines, nil
}

// RemoveWorktree removes a remote worktree and deletes its branch only when
// branchTip is non-empty and the branch still points at that commit.
func RemoveWorktree(ctx context.Context, host, repo, wt, branch, branchTip string) error {
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return err
	}
	args := []string{repo, wt}
	body := `git -C "$1" worktree remove --force "$2"`
	if branchTip != "" {
		args = append(args, branch, branchTip)
		body = `cur=$(git -C "$1" rev-parse --verify "refs/heads/$3^{commit}" 2>/dev/null) || cur=
if [ -z "$cur" ] || [ "$cur" != "$4" ]; then
  printf 'remote branch %s no longer points at %s\n' "$3" "$4" >&2
  exit 1
fi
` + body + ` && git -C "$1" update-ref -d "refs/heads/$3" "$4"`
	}
	_, err = runRemoteScript(ctx, sshTarget, nil, args, body)
	return err
}

// DiscardCommand returns the exact ssh command that discards uncommitted
// changes in wt on host.
func DiscardCommand(host, wt string) (string, error) {
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return "", err
	}
	script := buildRemoteScript([]string{wt}, `git -C "$1" reset --hard HEAD && git -C "$1" clean -ffd`)
	return "ssh " + shell.Quote(sshTarget) + " " + shell.Quote(script), nil
}

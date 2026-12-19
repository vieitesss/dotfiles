package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"subagent/internal/remote"
	"subagent/internal/state"
)

func runFetch(ctx context.Context, errOut io.Writer, args []string) error {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("fetch needs exactly one NAME")
	}
	rec, _, ok, err := resolveTarget(state.Open(), args[0])
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no Subagent or window named %s", args[0])
	}
	if rec.Host == "local" {
		fmt.Fprintf(errOut, "[subagent] %s is local; nothing to fetch\n", rec.Name)
		return nil
	}
	if rec.Name == "" || rec.CWD == "" || rec.Main == "" || rec.Report == "" || rec.RemoteReport == "" {
		return fmt.Errorf("incomplete remote window state for %s", rec.Window)
	}

	sshTarget, err := remote.SSHTarget(rec.Host)
	if err != nil {
		return err
	}
	info, err := remote.WorktreeInfo(ctx, rec.Host, rec.CWD, rec.Name)
	if err != nil {
		return fmt.Errorf("ssh %s failed while reading %s: %w", rec.Host, rec.CWD, err)
	}
	switch info.Status {
	case "ok":
	case "wt-missing":
		return fmt.Errorf("remote worktree on %s is gone: %s", rec.Host, rec.CWD)
	case "not-git":
		return fmt.Errorf("remote worktree on %s is not a git checkout: %s", rec.Host, rec.CWD)
	case "no-branch":
		return fmt.Errorf("remote branch %s not found in %s on %s", rec.Name, info.Repo, rec.Host)
	default:
		return fmt.Errorf("unexpected remote worktree status %q on %s", info.Status, rec.Host)
	}

	remoteTip, err := fetchRemoteBranch(ctx, sshTarget, info.Repo, rec.Name, rec.Main)
	if err != nil {
		return err
	}
	branchRef := "refs/heads/" + rec.Name
	localTip, exists := gitRefCommit(ctx, rec.Main, branchRef)
	switch {
	case !exists:
		if _, raw, err := gitCommand(ctx, rec.Main, "update-ref", branchRef, remoteTip); err != nil {
			return fmt.Errorf("cannot create local branch %s at %s: %v", rec.Name, remoteTip, gitErr(err, raw))
		}
		fmt.Fprintf(errOut, "[subagent] created local branch %s at %s\n", rec.Name, remoteTip)
	case localTip == remoteTip:
		fmt.Fprintf(errOut, "[subagent] local branch %s already matches %s/%s\n", rec.Name, rec.Host, rec.Name)
	case gitIsAncestor(ctx, rec.Main, localTip, remoteTip):
		worktree, ok := branchWorktree(ctx, rec.Main, rec.Name)
		if ok {
			return fmt.Errorf("local branch %s is checked out in worktree %s; refusing to move it", rec.Name, worktree)
		}
		if _, raw, err := gitCommand(ctx, rec.Main, "update-ref", branchRef, remoteTip, localTip); err != nil {
			return fmt.Errorf("cannot fast-forward local branch %s to %s: %v", rec.Name, remoteTip, gitErr(err, raw))
		}
		fmt.Fprintf(errOut, "[subagent] fast-forwarded local branch %s to %s\n", rec.Name, remoteTip)
	case gitIsAncestor(ctx, rec.Main, remoteTip, localTip):
		fmt.Fprintf(errOut, "[subagent] local branch %s already contains %s/%s\n", rec.Name, rec.Host, rec.Name)
	default:
		return fmt.Errorf("local branch %s has diverged from %s/%s (local %s, remote %s); refusing to force-update it",
			rec.Name, rec.Host, rec.Name, localTip, remoteTip)
	}

	copied, err := remote.CopyReport(ctx, rec.Host, rec.RemoteReport, rec.Report)
	if err != nil {
		return fmt.Errorf("cannot copy report from %s: %w", rec.Host, err)
	}
	if copied {
		fmt.Fprintf(errOut, "[subagent] copied report to %s\n", rec.Report)
	} else {
		fmt.Fprintf(errOut, "[subagent] no report on %s at %s\n", rec.Host, rec.RemoteReport)
	}
	return nil
}

func fetchEnv() []string {
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
	}
	return env
}

func fetchRemoteBranch(ctx context.Context, sshTarget, remoteRepo, branch, localMain string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", localMain, "fetch", sshTarget+":"+remoteRepo, "refs/heads/"+branch)
	cmd.Env = fetchEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git fetch from %s failed for branch %s: %v", sshTarget, branch, gitErr(err, string(out)))
	}
	tip, _, err := gitCommand(ctx, localMain, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", fmt.Errorf("cannot resolve fetched branch %s: %w", branch, err)
	}
	return tip, nil
}

func gitCommand(ctx context.Context, repo string, args ...string) (value, raw string, err error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	out, err := cmd.CombinedOutput()
	raw = string(out)
	return strings.TrimSpace(raw), raw, err
}

func gitErr(err error, output string) error {
	if msg := strings.TrimSpace(output); msg != "" {
		return fmt.Errorf("%w: %s", err, msg)
	}
	return err
}

func gitRefCommit(ctx context.Context, repo, ref string) (string, bool) {
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

func gitIsAncestor(ctx context.Context, repo, ancestor, descendant string) bool {
	return exec.CommandContext(ctx, "git", "-C", repo, "merge-base", "--is-ancestor", ancestor, descendant).Run() == nil
}

func branchWorktree(ctx context.Context, repo, branch string) (string, bool) {
	out, _, err := gitCommand(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false
	}
	var current string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "worktree ") {
			current = strings.TrimPrefix(line, "worktree ")
		}
		if line == "branch refs/heads/"+branch {
			return current, current != ""
		}
	}
	return "", false
}

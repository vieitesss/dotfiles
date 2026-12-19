package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"subagent/internal/remote"
	"subagent/internal/ssh"
	"subagent/internal/state"
)

var checkedOutAtRe = regexp.MustCompile(`(?i)checked out at ['"]([^'"]+)['"]`)

func runFetch(ctx context.Context, errOut io.Writer, args []string) error {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("fetch needs exactly one NAME")
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	rec, _, ok, err := state.Open().Resolve(args[0])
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

	conn, err := remote.Connect(rec.Host)
	if err != nil {
		return err
	}
	info, err := conn.WorktreeInfo(ctx, remoteRepoForRecord(rec), rec.CWD, rec.Name)
	if err != nil {
		return fmt.Errorf("ssh %s failed while reading %s: %w", rec.Host, rec.CWD, err)
	}
	switch info.Status {
	case "ok":
	case "wt-missing":
		if info.Tip == "" {
			return fmt.Errorf("remote worktree on %s is gone: %s", rec.Host, rec.CWD)
		}
	case "not-git":
		return fmt.Errorf("remote worktree on %s is not a git checkout: %s", rec.Host, rec.CWD)
	case "no-branch":
		if info.Head == "" {
			return fmt.Errorf("remote branch %s not found in %s on %s", rec.Name, info.Repo, rec.Host)
		}
	default:
		return fmt.Errorf("unexpected remote worktree status %q on %s", info.Status, rec.Host)
	}

	branchRef := "refs/heads/" + rec.Name
	localTip, exists := gitRefCommit(ctx, rec.Main, branchRef)
	target := info.Tip
	if target == "" {
		target = info.Head
	}
	if info.Tip != "" && info.Head != "" && info.Head != info.Tip {
		for _, commit := range []string{info.Tip, info.Head} {
			if !localHasCommit(ctx, rec.Main, commit) {
				if out, err := gitFetch(ctx, conn.Target(), info.Repo, rec.Main, commit); err != nil {
					return fmt.Errorf("git fetch from %s failed for branch %s: %v", conn.Target(), rec.Name, gitErr(err, string(out)))
				}
			}
		}
		switch {
		case gitIsAncestor(ctx, rec.Main, info.Tip, info.Head):
			target = info.Head
		case gitIsAncestor(ctx, rec.Main, info.Head, info.Tip):
			target = info.Tip
		default:
			return fmt.Errorf("remote worktree HEAD %s and branch %s on %s have diverged; refusing to update local branch %s",
				info.Head, info.Tip, rec.Host, rec.Name)
		}
	}
	switch {
	case exists && localTip == target:
		fmt.Fprintf(errOut, "[subagent] local branch %s already matches %s/%s\n", rec.Name, rec.Host, rec.Name)
	case exists && gitIsAncestor(ctx, rec.Main, target, localTip):
		fmt.Fprintf(errOut, "[subagent] local branch %s already contains %s/%s\n", rec.Name, rec.Host, rec.Name)
	default:
		localAncestor := exists && gitIsAncestor(ctx, rec.Main, localTip, target)
		source := target
		if info.Tip != "" && target == info.Tip {
			source = branchRef
		}
		out, fetchErr := gitFetch(ctx, conn.Target(), info.Repo, rec.Main, source+":refs/heads/"+rec.Name)
		if fetchErr != nil {
			text := string(out)
			lower := strings.ToLower(text)
			if strings.Contains(lower, "checked out") {
				if m := checkedOutAtRe.FindStringSubmatch(text); len(m) > 1 {
					return fmt.Errorf("local branch %s is checked out in worktree %s; refusing to move it", rec.Name, m[1])
				}
				return fmt.Errorf("local branch %s is checked out in a worktree; refusing to move it: %v", rec.Name, gitErr(fetchErr, text))
			}
			if exists && !localAncestor && (strings.Contains(lower, "non-fast-forward") ||
				strings.Contains(lower, "not possible to fast-forward") || strings.Contains(lower, "fetch first")) {
				return fmt.Errorf("local branch %s has diverged from %s/%s (local %s, remote %s); refusing to force-update it",
					rec.Name, rec.Host, rec.Name, localTip, target)
			}
			return fmt.Errorf("git fetch from %s failed for branch %s: %v", conn.Target(), rec.Name, gitErr(fetchErr, text))
		}
		if exists {
			fmt.Fprintf(errOut, "[subagent] fast-forwarded local branch %s to %s\n", rec.Name, target)
		} else {
			fmt.Fprintf(errOut, "[subagent] created local branch %s at %s\n", rec.Name, target)
		}
	}

	copied, err := conn.CopyReport(ctx, rec.RemoteReport, rec.Report)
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

func gitFetch(ctx context.Context, sshTarget, remoteRepo, localMain string, args ...string) ([]byte, error) {
	cmdArgs := append([]string{"-C", localMain, "fetch", sshTarget + ":" + remoteRepo}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	cmd.Env = ssh.GitEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return cmd.CombinedOutput()
}

func localHasCommit(ctx context.Context, repo, commit string) bool {
	return exec.CommandContext(ctx, "git", "-C", repo, "cat-file", "-e", commit+"^{commit}").Run() == nil
}

func remoteRepoForRecord(rec state.Record) string {
	if rec.RemoteReport == "" {
		return ""
	}
	reports := filepath.Dir(rec.RemoteReport)
	if filepath.Base(reports) != "reports" {
		return ""
	}
	agents := filepath.Dir(reports)
	if filepath.Base(agents) != ".agents" {
		return ""
	}
	return filepath.Dir(agents)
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

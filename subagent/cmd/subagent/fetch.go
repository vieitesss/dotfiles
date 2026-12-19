package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"subagent/internal/remote"
	"subagent/internal/ssh"
	"subagent/internal/state"
)

func runFetch(ctx context.Context, errOut io.Writer, args []string) error {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("fetch needs exactly one NAME")
	}
	ctx, stop := catchSignals(ctx, os.Interrupt, syscall.SIGTERM)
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
	privateBase := fmt.Sprintf("refs/subagent/%d-%d", os.Getpid(), time.Now().UnixNano())
	branchFetchRef := privateBase + "/branch"
	headFetchRef := privateBase + "/head"
	defer deleteRefs(rec.Main, branchFetchRef, headFetchRef)

	branchCommit := ""
	if info.Tip != "" {
		commit, out, err := fetchRemoteRef(ctx, conn.Target(), info.Repo, rec.Main, branchRef, branchFetchRef)
		if err != nil {
			return fmt.Errorf("git fetch from %s failed for branch %s: %v", conn.Target(), rec.Name, gitErr(err, string(out)))
		}
		if !gitIsAncestor(ctx, rec.Main, info.Tip, commit) {
			return fmt.Errorf("remote branch %s on %s moved to %s, which does not contain %s; refusing to update local branch %s",
				rec.Name, rec.Host, commit, info.Tip, rec.Name)
		}
		branchCommit = commit
	}

	headCommit := ""
	if info.Head != "" && info.Head != info.Tip {
		commit, out, err := fetchRemoteRef(ctx, conn.Target(), rec.CWD, rec.Main, "HEAD", headFetchRef)
		if err != nil {
			return fmt.Errorf("git fetch from %s failed for branch %s: %v", conn.Target(), rec.Name, gitErr(err, string(out)))
		}
		if !gitIsAncestor(ctx, rec.Main, info.Head, commit) {
			return fmt.Errorf("remote worktree HEAD %s on %s moved to %s, which does not contain it; refusing to update local branch %s",
				info.Head, rec.Host, commit, rec.Name)
		}
		headCommit = commit
	}

	target := info.Tip
	result := branchCommit
	privateRef := branchFetchRef
	if target == "" {
		target = info.Head
		result = headCommit
		privateRef = headFetchRef
	}
	diverge := false
	if info.Tip != "" && info.Head != "" && info.Head != info.Tip {
		switch {
		case gitIsAncestor(ctx, rec.Main, info.Tip, info.Head):
			target = info.Head
			result = headCommit
			privateRef = headFetchRef
		case gitIsAncestor(ctx, rec.Main, info.Head, info.Tip):
			target = info.Tip
			result = branchCommit
			privateRef = branchFetchRef
		default:
			diverge = true
			fmt.Fprintf(errOut, "[subagent] remote worktree HEAD %s and branch %s on %s have diverged; saving HEAD on local branch %s-head\n",
				info.Head, info.Tip, rec.Host, rec.Name)
		}
	}
	if diverge {
		if err := updateLocalBranch(ctx, errOut, rec.Main, rec.Name, branchFetchRef, info.Tip, branchCommit, rec.Host+"/"+rec.Name, rec.Name); err != nil {
			return err
		}
		headBranch := rec.Name + "-head"
		if err := updateLocalBranch(ctx, errOut, rec.Main, headBranch, headFetchRef, info.Head, headCommit, rec.Host+"/"+headBranch, rec.Name); err != nil {
			return err
		}
	} else if err := updateLocalBranch(ctx, errOut, rec.Main, rec.Name, privateRef, target, result, rec.Host+"/"+rec.Name, rec.Name); err != nil {
		return err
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

func updateLocalBranch(ctx context.Context, errOut io.Writer, repo, branch, privateRef, checked, commit, remoteLabel, fetchName string) error {
	branchRef := "refs/heads/" + branch
	localTip, exists := gitRefCommit(ctx, repo, branchRef)
	switch {
	case exists && localTip == checked:
		fmt.Fprintf(errOut, "[subagent] local branch %s already matches %s\n", branch, remoteLabel)
		return nil
	case exists && gitIsAncestor(ctx, repo, checked, localTip):
		fmt.Fprintf(errOut, "[subagent] local branch %s already contains %s\n", branch, remoteLabel)
		return nil
	}
	if exists && !gitIsAncestor(ctx, repo, localTip, commit) {
		return fmt.Errorf("local branch %s has diverged from %s (local %s, remote %s); refusing to force-update it; rename it with `git branch -m %s %s-old`, then run `subagent fetch %s` again",
			branch, remoteLabel, localTip, commit, branch, branch, fetchName)
	}
	out, err := gitFetch(ctx, repo, ".", privateRef+":"+branchRef)
	if err != nil {
		if path, ok := checkedOutWorktree(out); ok {
			return fmt.Errorf("local branch %s is checked out in worktree %s; refusing to move it; switch that worktree to another branch first", branch, path)
		}
		return fmt.Errorf("cannot update local branch %s to %s: %v", branch, commit, gitErr(err, string(out)))
	}
	if exists {
		fmt.Fprintf(errOut, "[subagent] fast-forwarded local branch %s to %s\n", branch, commit)
	} else {
		fmt.Fprintf(errOut, "[subagent] created local branch %s at %s\n", branch, commit)
	}
	return nil
}

func checkedOutWorktree(out []byte) (string, bool) {
	msg := string(out)
	const marker = "checked out at '"
	i := strings.Index(msg, marker)
	if i < 0 {
		return "", false
	}
	rest := msg[i+len(marker):]
	j := strings.Index(rest, "'")
	if j < 0 {
		return "", false
	}
	return rest[:j], true
}

func deleteRefs(repo string, refs ...string) {
	for _, ref := range refs {
		_ = exec.Command("git", "-C", repo, "update-ref", "-d", ref).Run()
	}
}

func gitFetch(ctx context.Context, localMain, remoteSpec string, args ...string) ([]byte, error) {
	cmdArgs := append([]string{"-C", localMain, "fetch", remoteSpec}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	cmd.Env = ssh.GitEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	return cmd.CombinedOutput()
}

func fetchRemoteRef(ctx context.Context, sshTarget, remotePath, localMain, ref, privateRef string) (string, []byte, error) {
	out, err := gitFetch(ctx, localMain, sshTarget+":"+remotePath, ref+":"+privateRef)
	if err != nil {
		return "", out, err
	}
	commit, ok := gitRefCommit(ctx, localMain, privateRef)
	if !ok {
		return "", out, fmt.Errorf("cannot resolve fetched %s", ref)
	}
	return commit, out, nil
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

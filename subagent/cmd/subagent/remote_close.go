package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"subagent/internal/remote"
	"subagent/internal/rex"
	"subagent/internal/state"
)

func closeRemote(ctx context.Context, errOut io.Writer, rec state.Record, statePath string) error {
	rexClient, err := rex.Find()
	if err != nil {
		return err
	}
	if err := closeWindow(ctx, rexClient, errOut, rec, statePath, "remote worktree and branch untouched"); err != nil {
		return err
	}

	if rec.CWD == "" || rec.Name == "" {
		return fmt.Errorf("remote worktree or branch missing from %s; kept record %s", rec.Host, statePath)
	}

	conn, err := remote.Connect(rec.Host)
	if err != nil {
		return fmt.Errorf("ssh %s failed while checking %s: %v; kept record %s", rec.Host, rec.CWD, err, statePath)
	}
	info, err := conn.WorktreeInfo(ctx, remoteRepoForRecord(rec), rec.CWD, rec.Name)
	if err != nil {
		return fmt.Errorf("ssh %s failed while checking %s: %v; kept record %s", rec.Host, rec.CWD, err, statePath)
	}
	switch info.Status {
	case "wt-missing":
		if info.Tip != "" {
			if rec.Main == "" {
				return fmt.Errorf("remote worktree %s on %s is already gone, but no local main checkout is recorded to check remote branch %s; kept record %s",
					rec.CWD, rec.Host, rec.Name, statePath)
			}
			if st, err := os.Stat(rec.Main); err != nil || !st.IsDir() {
				return fmt.Errorf("remote worktree %s on %s is already gone, but local main checkout %s is missing; kept record %s",
					rec.CWD, rec.Host, rec.Main, statePath)
			}
			if !localContainsCommit(ctx, rec.Main, info.Tip) {
				return fmt.Errorf("remote worktree %s on %s is already gone; remote branch %s has commits not in the local repo (%s); kept record %s\n[subagent] run `subagent fetch %s`, then `subagent close %s`",
					rec.CWD, rec.Host, rec.Name, info.Tip, statePath, rec.Name, rec.Name)
			}
			if err := conn.RemoveWorktree(ctx, info.Repo, rec.CWD, rec.Name, info.Tip, ""); err != nil {
				return fmt.Errorf("could not delete remote branch %s on %s: %v; branch left, kept record %s%s", rec.Name, rec.Host, err, statePath, closeRetryHint(rec.Name, err))
			}
		}
		if err := state.RemoveFile(statePath); err != nil {
			return err
		}
		if info.Tip != "" {
			fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone; removed remote branch %s\n", rec.CWD, rec.Host, rec.Name)
		} else {
			fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone\n", rec.CWD, rec.Host)
		}
		return nil
	case "not-git":
		return fmt.Errorf("remote worktree %s on %s is not a git checkout; kept record %s", rec.CWD, rec.Host, statePath)
	case "ok", "no-branch":
	default:
		return fmt.Errorf("unexpected remote worktree status %q on %s; kept record %s", info.Status, rec.Host, statePath)
	}

	dirty, err := conn.DirtyWorktree(ctx, rec.CWD)
	if err != nil {
		return fmt.Errorf("ssh %s failed while checking uncommitted changes in %s: %v; kept record %s", rec.Host, rec.CWD, err, statePath)
	}

	var problems []string
	if info.Status == "ok" || (info.Status == "no-branch" && info.Head != "") {
		if rec.Main == "" {
			return fmt.Errorf("no local main checkout recorded for remote branch %s; kept remote worktree %s, branch %s and record %s",
				rec.Name, rec.CWD, rec.Name, statePath)
		}
		if st, err := os.Stat(rec.Main); err != nil || !st.IsDir() {
			return fmt.Errorf("local main checkout %s is missing; kept remote worktree %s, branch %s and record %s",
				rec.Main, rec.CWD, rec.Name, statePath)
		}
		missing := false
		if info.Tip != "" && !localContainsCommit(ctx, rec.Main, info.Tip) {
			problems = append(problems, fmt.Sprintf("remote branch %s on %s has commits not in the local repo (%s); kept remote worktree %s, branch %s and record %s",
				rec.Name, rec.Host, info.Tip, rec.CWD, rec.Name, statePath))
			missing = true
		}
		if info.Head != "" && info.Head != info.Tip && !localContainsCommit(ctx, rec.Main, info.Head) {
			problems = append(problems, fmt.Sprintf("remote worktree HEAD on %s has commits not in the local repo (%s); kept remote worktree %s, branch %s and record %s",
				rec.Host, info.Head, rec.CWD, rec.Name, statePath))
			missing = true
		}
		if missing {
			problems = append(problems, fmt.Sprintf("run `subagent fetch %s`, then `subagent close %s`", rec.Name, rec.Name))
		}
	}
	if len(dirty) > 0 {
		problems = append(problems, fmt.Sprintf("remote worktree %s on %s has uncommitted changes; kept remote worktree %s, branch %s and record %s",
			rec.CWD, rec.Host, rec.CWD, rec.Name, statePath))
		problems = append(problems, "uncommitted changes:")
		for _, line := range dirty {
			problems = append(problems, "  "+line)
		}
		problems = append(problems, fmt.Sprintf("to keep them, commit them in worktree %s on %s, then run `subagent fetch %s`, then `subagent close %s`",
			rec.CWD, rec.Host, rec.Name, rec.Name))
		discard, err := conn.DiscardCommand(rec.CWD)
		if err != nil {
			problems = append(problems, fmt.Sprintf("cannot build discard command: %v", err))
		} else {
			problems = append(problems, "to discard them and delete the uncommitted changes: "+discard)
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n[subagent] "))
	}

	deleteBranch := info.Status == "ok"
	branchTip := ""
	if deleteBranch {
		branchTip = info.Tip
	}
	if err := conn.RemoveWorktree(ctx, info.Repo, rec.CWD, rec.Name, branchTip, info.Head); err != nil {
		return fmt.Errorf("could not remove remote worktree %s or branch %s on %s: %v; kept record %s%s",
			rec.CWD, rec.Name, rec.Host, err, statePath, closeRetryHint(rec.Name, err))
	}
	if err := state.RemoveFile(statePath); err != nil {
		return err
	}
	if deleteBranch {
		fmt.Fprintf(errOut, "[subagent] removed remote worktree %s and branch %s on %s\n", rec.CWD, rec.Name, rec.Host)
	} else {
		fmt.Fprintf(errOut, "[subagent] removed remote worktree %s on %s (branch %s was already gone)\n", rec.CWD, rec.Host, rec.Name)
	}
	return nil
}

func closeRetryHint(name string, err error) string {
	msg := err.Error()
	if strings.Contains(msg, "HEAD moved from") || strings.Contains(msg, "no longer points at") {
		return fmt.Sprintf("; run `subagent close %s` again", name)
	}
	return ""
}

func localContainsCommit(ctx context.Context, localMain, commit string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", localMain, "for-each-ref", "--contains", commit, "refs/heads")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

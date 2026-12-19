package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"subagent/internal/remote"
	"subagent/internal/rex"
	"subagent/internal/state"
)

func closeRemote(ctx context.Context, errOut io.Writer, rec state.Record, statePath string) (int, error) {
	rexClient, err := rex.Find()
	if err != nil {
		return 1, err
	}

	closeOut, closeCode, closeErr := rexClient.CloseWindow(ctx, rec.Host, rec.Window)
	switch {
	case closeCode == 0:
		fmt.Fprintf(errOut, "[subagent] closed window %s on %s\n", rec.Window, rec.Host)
	case closeCode == 3 && windowTargetNotFoundRe.MatchString(closeOut):
		fmt.Fprintf(errOut, "[subagent] window %s on %s is already gone\n", rec.Window, rec.Host)
	default:
		msg := closeOut
		if msg == "" && closeErr != nil {
			msg = closeErr.Error()
		}
		fmt.Fprintf(errOut, "[subagent] rex could not close window %s on %s: %s\n", rec.Window, rec.Host, msg)
		fmt.Fprintf(errOut, "[subagent] kept record %s; remote worktree and branch untouched\n", statePath)
		return 1, nil
	}

	if rec.CWD == "" || rec.Name == "" {
		fmt.Fprintf(errOut, "[subagent] remote worktree or branch missing from %s; kept record %s\n", rec.Host, statePath)
		return 1, nil
	}

	conn, err := remote.Connect(rec.Host)
	if err != nil {
		fmt.Fprintf(errOut, "[subagent] ssh %s failed while checking %s: %v; kept record %s\n", rec.Host, rec.CWD, err, statePath)
		return 1, nil
	}
	info, err := conn.WorktreeInfo(ctx, remoteRepoForRecord(rec), rec.CWD, rec.Name)
	if err != nil {
		fmt.Fprintf(errOut, "[subagent] ssh %s failed while checking %s: %v; kept record %s\n", rec.Host, rec.CWD, err, statePath)
		return 1, nil
	}
	switch info.Status {
	case "wt-missing":
		if info.Tip != "" {
			if rec.Main == "" {
				fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone, but no local main checkout is recorded to check remote branch %s; kept record %s\n",
					rec.CWD, rec.Host, rec.Name, statePath)
				return 1, nil
			}
			if st, err := os.Stat(rec.Main); err != nil || !st.IsDir() {
				fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone, but local main checkout %s is missing; kept record %s\n",
					rec.CWD, rec.Host, rec.Main, statePath)
				return 1, nil
			}
			if !localContainsCommit(ctx, rec.Main, info.Tip) {
				fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone; remote branch %s has commits not in the local repo (%s); kept record %s\n",
					rec.CWD, rec.Host, rec.Name, info.Tip, statePath)
				fmt.Fprintf(errOut, "[subagent] run `subagent fetch %s`, then `subagent close %s`\n", rec.Name, rec.Name)
				return 1, nil
			}
		}
		if err := state.RemoveFile(statePath); err != nil {
			return 1, err
		}
		fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is already gone\n", rec.CWD, rec.Host)
		return 0, nil
	case "not-git":
		fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s is not a git checkout; kept record %s\n", rec.CWD, rec.Host, statePath)
		return 1, nil
	case "ok", "no-branch":
	default:
		fmt.Fprintf(errOut, "[subagent] unexpected remote worktree status %q on %s; kept record %s\n", info.Status, rec.Host, statePath)
		return 1, nil
	}

	dirty, err := conn.DirtyWorktree(ctx, rec.CWD)
	if err != nil {
		fmt.Fprintf(errOut, "[subagent] ssh %s failed while checking uncommitted changes in %s: %v; kept record %s\n", rec.Host, rec.CWD, err, statePath)
		return 1, nil
	}

	refused := false
	if info.Status == "ok" || (info.Status == "no-branch" && info.Head != "") {
		if rec.Main == "" {
			fmt.Fprintf(errOut, "[subagent] no local main checkout recorded for remote branch %s; kept remote worktree %s, branch %s and record %s\n",
				rec.Name, rec.CWD, rec.Name, statePath)
			return 1, nil
		}
		if info, err := os.Stat(rec.Main); err != nil || !info.IsDir() {
			fmt.Fprintf(errOut, "[subagent] local main checkout %s is missing; kept remote worktree %s, branch %s and record %s\n",
				rec.Main, rec.CWD, rec.Name, statePath)
			return 1, nil
		}
		missing := false
		if info.Tip != "" && !localContainsCommit(ctx, rec.Main, info.Tip) {
			fmt.Fprintf(errOut, "[subagent] remote branch %s on %s has commits not in the local repo (%s); kept remote worktree %s, branch %s and record %s\n",
				rec.Name, rec.Host, info.Tip, rec.CWD, rec.Name, statePath)
			missing = true
		}
		if info.Head != "" && info.Head != info.Tip && !localContainsCommit(ctx, rec.Main, info.Head) {
			fmt.Fprintf(errOut, "[subagent] remote worktree HEAD on %s has commits not in the local repo (%s); kept remote worktree %s, branch %s and record %s\n",
				rec.Host, info.Head, rec.CWD, rec.Name, statePath)
			missing = true
		}
		if missing {
			fmt.Fprintf(errOut, "[subagent] run `subagent fetch %s`, then `subagent close %s`\n", rec.Name, rec.Name)
			refused = true
		}
	}
	if len(dirty) > 0 {
		fmt.Fprintf(errOut, "[subagent] remote worktree %s on %s has uncommitted changes; kept remote worktree %s, branch %s and record %s\n",
			rec.CWD, rec.Host, rec.CWD, rec.Name, statePath)
		fmt.Fprintf(errOut, "[subagent] uncommitted changes:\n")
		for _, line := range dirty {
			fmt.Fprintf(errOut, "[subagent]   %s\n", line)
		}
		discard, err := conn.DiscardCommand(rec.CWD)
		if err != nil {
			fmt.Fprintf(errOut, "[subagent] cannot build discard command: %v\n", err)
		} else {
			fmt.Fprintf(errOut, "[subagent] discard them with: %s\n", discard)
		}
		refused = true
	}
	if refused {
		return 1, nil
	}

	deleteBranch := info.Status == "ok"
	branchTip := ""
	if deleteBranch {
		branchTip = info.Tip
	}
	if err := conn.RemoveWorktree(ctx, info.Repo, rec.CWD, rec.Name, branchTip); err != nil {
		fmt.Fprintf(errOut, "[subagent] could not remove remote worktree %s or branch %s on %s: %v; kept record %s\n",
			rec.CWD, rec.Name, rec.Host, err, statePath)
		return 1, nil
	}
	if err := state.RemoveFile(statePath); err != nil {
		return 1, err
	}
	if deleteBranch {
		fmt.Fprintf(errOut, "[subagent] removed remote worktree %s and branch %s on %s\n", rec.CWD, rec.Name, rec.Host)
	} else {
		fmt.Fprintf(errOut, "[subagent] removed remote worktree %s on %s (branch %s was already gone)\n", rec.CWD, rec.Host, rec.Name)
	}
	return 0, nil
}

func localContainsCommit(ctx context.Context, localMain, commit string) bool {
	cmd := exec.CommandContext(ctx, "git", "-C", localMain, "for-each-ref", "--contains", commit, "refs/heads")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
}

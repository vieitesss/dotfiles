package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"subagent/internal/proc"
	"subagent/internal/rex"
	"subagent/internal/state"
)

var windowTargetNotFoundRe = regexp.MustCompile(`(?i)window target .*not found`)

func runClose(ctx context.Context, errOut io.Writer, args []string) error {
	if len(args) != 1 {
		return errors.New("close needs exactly one WINDOW")
	}
	target := args[0]

	rec, statePath, ok, err := state.Open().Resolve(target)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no Subagent or window named %s", target)
	}

	if rec.Host != "local" {
		return closeRemote(ctx, errOut, rec, statePath)
	}

	rexClient, err := rex.Find()
	if err != nil {
		return err
	}

	worktree, boundary, isMain, candidates, treeKnown := snapshotWindowWorktree(ctx, rexClient, rec)
	if err := closeWindow(ctx, rexClient, errOut, rec, statePath, "stopped nothing"); err != nil {
		return err
	}

	if err := state.RemoveFile(statePath); err != nil {
		return err
	}

	if worktree == "" {
		fmt.Fprintf(errOut, "[subagent] no worktree recorded for %s; nothing to reap\n", rec.Window)
		return nil
	}
	if isMain {
		fmt.Fprintf(errOut, "[subagent] %s ran in the main checkout %s; not reaping its processes\n", rec.Window, boundary)
		return nil
	}
	if !treeKnown {
		fmt.Fprintf(errOut, "[subagent] cannot read the process tree of %s (is rex reachable?); not reaping\n", rec.Window)
		return nil
	}

	grace, poll := proc.ReapTimingsFromEnv()
	return proc.Reap(ctx, boundary, candidates, grace, poll, errOut)
}

func closeWindow(ctx context.Context, rexClient *rex.Client, errOut io.Writer, rec state.Record, statePath, kept string) error {
	closeOut, closeCode, closeErr := rexClient.CloseWindow(ctx, rec.Host, rec.Window)
	on := ""
	if rec.Host != "local" {
		on = " on " + rec.Host
	}
	switch {
	case closeCode == 0:
		fmt.Fprintf(errOut, "[subagent] closed window %s%s\n", rec.Window, on)
	case closeCode == 3 && windowTargetNotFoundRe.MatchString(closeOut):
		fmt.Fprintf(errOut, "[subagent] window %s%s is already gone\n", rec.Window, on)
	default:
		msg := closeOut
		if msg == "" && closeErr != nil {
			msg = closeErr.Error()
		}
		return fmt.Errorf("rex could not close window %s%s: %s\n[subagent] kept record %s; %s", rec.Window, on, msg, statePath, kept)
	}
	return nil
}

func snapshotWindowWorktree(ctx context.Context, rexClient *rex.Client, rec state.Record) (worktree, boundary string, isMain bool, candidates []proc.Candidate, treeKnown bool) {
	if rec.CWD == "" || rec.Block == "" {
		return "", "", false, nil, true
	}
	info, err := os.Stat(rec.CWD)
	if err != nil || !info.IsDir() {
		return "", "", false, nil, true
	}
	worktree = evalPhysicalDir(rec.CWD)
	boundary, isMain = worktreeBoundary(ctx, worktree)
	if isMain {
		return worktree, boundary, true, nil, true
	}

	_, rootPID := rexClient.Alive(ctx, rec.Host, rec.Block)
	if rootPID <= 0 {
		return worktree, boundary, false, nil, false
	}
	candidates, treeKnown = proc.SnapshotTree(ctx, rootPID)
	return worktree, boundary, false, candidates, treeKnown
}

func worktreeBoundary(ctx context.Context, dir string) (boundary string, isMain bool) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return dir, false
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 || lines[0] == "" || lines[1] == "" {
		return dir, false
	}
	boundary = evalPhysicalDir(lines[0])
	main := evalPhysicalDir(filepath.Dir(lines[1]))
	return boundary, main != "" && boundary == main
}

func evalPhysicalDir(dir string) string {
	if phys, err := filepath.EvalSymlinks(dir); err == nil {
		return phys
	}
	return filepath.Clean(dir)
}

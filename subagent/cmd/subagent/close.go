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

func runClose(ctx context.Context, errOut io.Writer, args []string) (int, error) {
	if len(args) != 1 {
		return 1, errors.New("close needs exactly one WINDOW")
	}
	target := args[0]

	rec, statePath, ok, err := resolveTarget(state.DefaultStore(), target)
	if err != nil {
		return 1, err
	}
	if !ok {
		return 1, fmt.Errorf("no Subagent or window named %s", target)
	}

	host := rec.Host
	if host == "" {
		host = "local"
	}
	if host != "local" {
		return 1, fmt.Errorf("remote close for %s is not built yet", host)
	}

	rexClient, err := rex.Find()
	if err != nil {
		return 1, err
	}

	worktree, boundary, isMain, candidates, treeKnown := snapshotWindowWorktree(ctx, rexClient, rec)

	closeOut, closeCode, closeErr := rexClient.CloseWindow(ctx, "", rec.Window)
	switch {
	case closeCode == 0:
		fmt.Fprintf(errOut, "[subagent] closed window %s\n", rec.Window)
	case closeCode == 3 && windowTargetNotFoundRe.MatchString(closeOut):
		fmt.Fprintf(errOut, "[subagent] window %s is already gone\n", rec.Window)
	default:
		msg := closeOut
		if msg == "" && closeErr != nil {
			msg = closeErr.Error()
		}
		fmt.Fprintf(errOut, "[subagent] rex could not close window %s: %s\n", rec.Window, msg)
		fmt.Fprintf(errOut, "[subagent] kept record %s; stopped nothing\n", statePath)
		return 1, nil
	}

	if err := state.RemoveFile(statePath); err != nil {
		return 1, err
	}

	if worktree == "" {
		fmt.Fprintf(errOut, "[subagent] no worktree recorded for %s; nothing to reap\n", rec.Window)
		return 0, nil
	}
	if isMain {
		fmt.Fprintf(errOut, "[subagent] %s ran in the main checkout %s; not reaping its processes\n", rec.Window, boundary)
		return 0, nil
	}
	if !treeKnown {
		fmt.Fprintf(errOut, "[subagent] cannot read the process tree of %s (is rex reachable?); not reaping\n", rec.Window)
		return 0, nil
	}

	grace, poll := proc.ReapTimingsFromEnv()
	if err := proc.Reap(ctx, boundary, candidates, grace, poll, errOut); err != nil {
		return 1, err
	}
	return 0, nil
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

	rawProc, err := rexClient.BlockProcess(ctx, "", rec.Block)
	if err != nil {
		return worktree, boundary, false, nil, false
	}
	rootPID, ok := proc.ParseRexChildPID(rawProc)
	if !ok {
		return worktree, boundary, false, nil, false
	}
	candidates, treeKnown = proc.SnapshotTree(ctx, rootPID)
	return worktree, boundary, false, candidates, treeKnown
}

func worktreeBoundary(ctx context.Context, dir string) (boundary string, isMain bool) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir").Output()
	if err == nil {
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) == 2 && lines[0] != "" && lines[1] != "" {
			boundary = evalPhysicalDir(lines[0])
			main := evalPhysicalDir(filepath.Dir(lines[1]))
			return boundary, main != "" && boundary == main
		}
	}
	boundary = dir
	if out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		if top := strings.TrimSuffix(string(out), "\n"); top != "" {
			boundary = evalPhysicalDir(top)
		}
	}
	main := mainCheckout(boundary)
	return boundary, main != "" && boundary == main
}

func evalPhysicalDir(dir string) string {
	if phys, err := filepath.EvalSymlinks(dir); err == nil {
		return phys
	}
	return filepath.Clean(dir)
}

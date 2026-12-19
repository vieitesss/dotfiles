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

	worktree, boundary, candidates, treeKnown := snapshotWindowWorktree(ctx, rexClient, rec)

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
	if main := mainRoot(ctx, boundary); main != "" && boundary == main {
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

func snapshotWindowWorktree(ctx context.Context, rexClient *rex.Client, rec state.Record) (worktree, boundary string, candidates []proc.Candidate, treeKnown bool) {
	if rec.CWD == "" || rec.Block == "" {
		return "", "", nil, true
	}
	info, err := os.Stat(rec.CWD)
	if err != nil || !info.IsDir() {
		return "", "", nil, true
	}
	worktree = evalPhysicalDir(rec.CWD)
	boundary, isMain := worktreeBoundary(ctx, worktree)
	if isMain {
		return worktree, boundary, nil, true
	}

	rawProc, err := rexClient.BlockProcess(ctx, "", rec.Block)
	if err != nil {
		return worktree, boundary, nil, false
	}
	rootPID, ok := proc.ParseRexChildPID(rawProc)
	if !ok {
		return worktree, boundary, nil, false
	}
	candidates, treeKnown = proc.SnapshotTree(ctx, rootPID)
	return worktree, boundary, candidates, treeKnown
}

func worktreeBoundary(ctx context.Context, dir string) (boundary string, isMain bool) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir").Output()
	if err == nil {
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		if len(lines) == 2 && lines[0] != "" && lines[1] != "" {
			boundary = evalPhysicalDir(lines[0])
			mainCheckout := evalPhysicalDir(filepath.Dir(lines[1]))
			return boundary, mainCheckout != "" && boundary == mainCheckout
		}
	}
	boundary = checkoutRoot(ctx, dir)
	if boundary == "" {
		boundary = dir
	}
	main := mainRoot(ctx, boundary)
	return boundary, main != "" && boundary == main
}

func checkoutRoot(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	top := strings.TrimSuffix(string(out), "\n")
	if top == "" {
		return ""
	}
	return evalPhysicalDir(top)
}

func mainRoot(ctx context.Context, dir string) string {
	common := gitCommonDir(ctx, dir)
	if common == "" {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	mainCheckout := filepath.Dir(common)
	return evalPhysicalDir(mainCheckout)
}

func gitCommonDir(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err == nil {
		if s := strings.TrimSuffix(string(out), "\n"); s != "" {
			return s
		}
	}
	out, err = exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(out), "\n")
}

func evalPhysicalDir(dir string) string {
	if phys, err := filepath.EvalSymlinks(dir); err == nil {
		return phys
	}
	return filepath.Clean(dir)
}

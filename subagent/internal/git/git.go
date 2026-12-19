// Package git provides Git checkout and worktree root lookups.
package git

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
)

// CheckoutRoot returns the physical top-level directory of dir's git worktree.
func CheckoutRoot(ctx context.Context, dir string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return "", exec.ErrNotFound
	}
	resolved, err := filepath.EvalSymlinks(top)
	if err != nil {
		return top, nil
	}
	return resolved, nil
}

// MainCheckout returns the main checkout directory sharing dir's git common dir,
// or "" if dir is not inside a git repository.
func MainCheckout(ctx context.Context, dir string) string {
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		out, err = exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			return ""
		}
	}
	common := strings.TrimSpace(string(out))
	if common == "" {
		return ""
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	return filepath.Dir(filepath.Clean(common))
}

// MainRoot returns the physical main checkout directory of dir, or "" outside git.
func MainRoot(ctx context.Context, dir string) string {
	main := MainCheckout(ctx, dir)
	if main == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(main)
	if err != nil {
		return main
	}
	return resolved
}

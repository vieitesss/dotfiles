package wait

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash"
	"hash/fnv"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// HarnessErrorLines is the number of trailing screen lines inspected for harness errors.
const HarnessErrorLines = 20

var harnessErrorPattern = regexp.MustCompile(
	`(?i)^[[:space:]]*(quota (has been exceeded|exceeded|exhausted)|do you trust (this folder|the files in this folder)|(error|api error)[: ].*(quota|rate.?limit|usage limit|insufficient_quota|overloaded|network error|fetch failed|econnreset|etimedout|server error|service unavailable|invalid api key|unauthori[sz]ed|forbidden))`,
)

// HarnessErrorLine returns the first matching harness error line within the last
// HarnessErrorLines lines of screenText, or empty string when none matches.
func HarnessErrorLine(screenText string) string {
	trimmed := strings.TrimRight(screenText, "\n")
	if trimmed == "" {
		return ""
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) > HarnessErrorLines {
		lines = lines[len(lines)-HarnessErrorLines:]
	}
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if harnessErrorPattern.MatchString(line) {
			return line
		}
	}
	return ""
}

// EnvProblems counts non-empty problem lines under the "## Environment problems"
// heading in reportPath, returning 0 if the file is unreadable or the heading is absent.
func EnvProblems(reportPath string) int {
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return 0
	}
	return countEnvProblems(string(data))
}

func countEnvProblems(content string) int {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	count := 0
	inside := false
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			inside = strings.EqualFold(strings.TrimSpace(line[3:]), "environment problems")
			continue
		}
		if !inside {
			continue
		}
		text := strings.TrimSpace(line)
		if strings.HasPrefix(text, "```") {
			continue
		}
		text = strings.TrimLeft(text, "-*>")
		text = strings.TrimSpace(text)
		text = strings.Trim(text, "_*")
		text = strings.TrimRight(text, ".!:;,")
		text = strings.TrimSpace(text)
		text = strings.ToLower(text)
		if text != "" && text != "none" && text != "none found" && text != "no problems" {
			count++
		}
	}
	return count
}

// WorktreeFingerprint returns a fingerprint of non-ignored paths and their
// sizes, modes, and dates in worktree (skipping .git and node_modules).
// Submodule and nested-repository directories returned by git ls-files are
// walked, and a non-git worktree is walked directly. Files deleted mid-walk
// are ignored.
func WorktreeFingerprint(ctx context.Context, worktree string) uint64 {
	if worktree == "" {
		return 0
	}
	if fp, ok := gitWorktreeFingerprint(ctx, worktree); ok {
		return fp
	}
	return walkDirFingerprint(worktree)
}

type worktreeHasher struct {
	h hash.Hash64
}

func newWorktreeHasher() *worktreeHasher {
	return &worktreeHasher{h: fnv.New64a()}
}

func (w *worktreeHasher) addDir(rel string) {
	w.addKind('d', rel, nil)
}

func (w *worktreeHasher) addMissing(rel string) {
	w.addKind('m', rel, nil)
}

func (w *worktreeHasher) addFile(rel string, info fs.FileInfo) {
	w.addKind('f', rel, info)
}

func (w *worktreeHasher) addKind(kind byte, rel string, info fs.FileInfo) {
	var buf [8]byte
	_, _ = w.h.Write([]byte{kind})
	binary.LittleEndian.PutUint64(buf[:], uint64(len(rel)))
	_, _ = w.h.Write(buf[:])
	_, _ = w.h.Write([]byte(rel))
	if info == nil {
		return
	}
	_, _ = w.h.Write([]byte{byte(info.Mode() >> 24), byte(info.Mode() >> 16), byte(info.Mode() >> 8), byte(info.Mode())})
	binary.LittleEndian.PutUint64(buf[:], uint64(info.Size()))
	_, _ = w.h.Write(buf[:])
	binary.LittleEndian.PutUint64(buf[:], uint64(info.ModTime().UnixNano()))
	_, _ = w.h.Write(buf[:])
}

func (w *worktreeHasher) sum() uint64 {
	return w.h.Sum64()
}

func gitWorktreeFingerprint(ctx context.Context, worktree string) (uint64, bool) {
	cmd := exec.CommandContext(
		ctx,
		"git", "-C", worktree,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard",
		"--", ".", ":(exclude,glob)node_modules/**", ":(exclude,glob)**/node_modules/**",
	)
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	wp := newWorktreeHasher()
	for _, rawRel := range bytes.Split(out, []byte{0}) {
		if len(rawRel) == 0 {
			continue
		}
		rel := strings.TrimSuffix(string(rawRel), "/")
		if rel == "" || hasSkippedComponent(rel) {
			continue
		}
		abs := filepath.Join(worktree, filepath.FromSlash(rel))
		info, err := os.Lstat(abs)
		if err != nil {
			wp.addMissing(rel)
			continue
		}
		if info.IsDir() {
			wp.addDir(rel)
			walkFingerprintTree(wp, rel, abs)
			continue
		}
		wp.addFile(rel, info)
	}
	return wp.sum(), true
}

// walkFingerprintTree adds every entry below root to wp with relRoot as the
// path prefix. It skips .git and node_modules at any depth.
func walkFingerprintTree(wp *worktreeHasher, relRoot, root string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || path == root {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		sub, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		rel := relRoot + "/" + filepath.ToSlash(sub)
		if d.IsDir() {
			wp.addDir(rel)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		wp.addFile(rel, info)
		return nil
	})
}

func walkDirFingerprint(worktree string) uint64 {
	wp := newWorktreeHasher()
	_ = filepath.WalkDir(worktree, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || path == worktree {
			return nil
		}
		name := d.Name()
		if name == ".git" || name == "node_modules" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(worktree, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			wp.addDir(rel)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		wp.addFile(rel, info)
		return nil
	})
	return wp.sum()
}

func hasSkippedComponent(rel string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".git" || part == "node_modules" {
			return true
		}
	}
	return false
}

// Package remote abstracts host-specific steps of subagent launch behind a
// single Target seam for local and SSH Hosts.
package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"subagent/internal/rex"
	"subagent/internal/state"
	"subagent/internal/wait"
)

// Prepared holds the resolved workspace paths, skills list, and Rex session ID
// produced by Target.Prepare.
type Prepared struct {
	CWD     string
	Main    string
	Skills  string
	Session string
}

// Target encapsulates the launch steps that differ between local and SSH Hosts.
type Target interface {
	ValidateLocal(skills []string) error
	CheckCaller(ctx context.Context, rexClient *rex.Client, getCaller func(context.Context) (string, error)) (string, error)
	Prepare(ctx context.Context, rexClient *rex.Client, name string, skills []string) (Prepared, error)
	PickReport(ctx context.Context, store *state.Store, localReport, reportName string) (remoteReport, promptReport string, err error)
	WritePrompt(ctx context.Context, name, promptText string) (promptPath string, remove func(), err error)
	ChildCommand(name, promptPath, caller, childScript string, agentCmd []string) []string
	WaitPromptRead(ctx context.Context, promptPath string, pollInterval time.Duration, maxPolls int) bool
	AfterBriefRead(ctx context.Context, rec state.Record) error
	KeptPromptNote(promptPath string) string
	Cleanup() error
}

// Open returns a Target for host ("local" or a configured SSH Host name).
func Open(host, localCWD, localMain string) Target {
	if host == "local" {
		return &localTarget{
			localCWD:  localCWD,
			localMain: localMain,
		}
	}
	return &remoteTarget{
		host:      host,
		localCWD:  localCWD,
		localMain: localMain,
	}
}

type localTarget struct {
	localCWD   string
	localMain  string
	mainDir    string
	skillsText string
	session    string
}

func (l *localTarget) ValidateLocal(skills []string) error {
	mainDir := l.localMain
	if mainDir == "" {
		mainDir = l.localCWD
	}
	l.mainDir = mainDir

	text, err := resolveLocalSkills(skills, l.localCWD, mainDir)
	if err != nil {
		return err
	}
	l.skillsText = text
	return nil
}

func (l *localTarget) CheckCaller(ctx context.Context, rexClient *rex.Client, getCaller func(context.Context) (string, error)) (string, error) {
	if os.Getenv("REX_BLOCK") == "" {
		return "", errors.New("REX_BLOCK is not set; run from a Rex terminal")
	}
	session, err := rexClient.WhoamiSession(ctx)
	if err != nil {
		return "", err
	}
	l.session = session
	return getCaller(ctx)
}

func (l *localTarget) Prepare(ctx context.Context, _ *rex.Client, _ string, _ []string) (Prepared, error) {
	if err := runLocalWorktreeSetup(ctx, l.localCWD, l.mainDir); err != nil {
		return Prepared{}, err
	}
	return Prepared{
		CWD:     l.localCWD,
		Main:    l.mainDir,
		Skills:  l.skillsText,
		Session: l.session,
	}, nil
}

func (l *localTarget) PickReport(_ context.Context, _ *state.Store, localReport, _ string) (string, string, error) {
	return "", localReport, nil
}

func (l *localTarget) WritePrompt(_ context.Context, name, promptText string) (string, func(), error) {
	promptFile, err := os.CreateTemp("", name+".*")
	if err != nil {
		return "", nil, fmt.Errorf("create prompt file: %w", err)
	}
	promptPath := promptFile.Name()
	remove := func() {
		_ = os.Remove(promptPath)
	}
	if _, err := io.WriteString(promptFile, promptText+"\n"); err != nil {
		_ = promptFile.Close()
		remove()
		return "", nil, fmt.Errorf("write prompt file: %w", err)
	}
	if err := promptFile.Close(); err != nil {
		remove()
		return "", nil, fmt.Errorf("close prompt file: %w", err)
	}
	return promptPath, remove, nil
}

func (l *localTarget) ChildCommand(name, promptPath, caller, childScript string, agentCmd []string) []string {
	shellBin := os.Getenv("SHELL")
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	cmd := make([]string, 0, 6+len(agentCmd))
	cmd = append(cmd, shellBin, "-lc", childScript, name, promptPath, caller)
	cmd = append(cmd, agentCmd...)
	return cmd
}

func (l *localTarget) WaitPromptRead(ctx context.Context, promptPath string, pollInterval time.Duration, maxPolls int) bool {
	for poll := 0; ; poll++ {
		if _, err := os.Stat(promptPath); errors.Is(err, os.ErrNotExist) {
			return true
		}
		if poll >= maxPolls {
			return false
		}
		if !wait.Pause(ctx, pollInterval) {
			return false
		}
	}
}

func (l *localTarget) AfterBriefRead(_ context.Context, _ state.Record) error {
	return nil
}

func (l *localTarget) KeptPromptNote(promptPath string) string {
	return fmt.Sprintf("prompt file kept at %s", promptPath)
}

func (l *localTarget) Cleanup() error { return nil }

func resolveLocalSkills(names []string, cwd, mainDir string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	home := state.ResolveHome()
	roots := []string{
		filepath.Join(cwd, ".agents", "skills"),
		filepath.Join(mainDir, ".agents", "skills"),
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".pi", "agent", "skills"),
		filepath.Join(home, ".gemini", "config", "skills"),
	}
	var missing []string
	var buf strings.Builder
	for _, name := range names {
		found := ""
		for _, root := range roots {
			candidate := filepath.Join(root, name, "SKILL.md")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				found = candidate
				break
			}
		}
		if found == "" {
			missing = append(missing, name)
			continue
		}
		fmt.Fprintf(&buf, "- %s: %s\n", name, found)
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("skills not installed for %s: %s", cwd, strings.Join(missing, " "))
	}
	return buf.String(), nil
}

func runLocalWorktreeSetup(ctx context.Context, cwd, mainDir string) error {
	hook := filepath.Join(cwd, ".agents", "worktree-setup")
	if !isExecutableFile(hook) {
		hook = filepath.Join(mainDir, ".agents", "worktree-setup")
		if !isExecutableFile(hook) {
			return nil
		}
	}
	outFile, err := os.CreateTemp("", "subagent-worktree-setup-*")
	if err != nil {
		return fmt.Errorf("create worktree setup log: %w", err)
	}
	outPath := outFile.Name()
	defer func() {
		_ = outFile.Close()
		_ = os.Remove(outPath)
	}()

	cmd := exec.CommandContext(ctx, hook)
	cmd.Dir = cwd
	cmd.Stdout = outFile
	cmd.Stderr = outFile
	if err := cmd.Run(); err != nil {
		out, _ := os.ReadFile(outPath)
		trimmed := strings.TrimRight(string(out), "\n")
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 {
			return fmt.Errorf("worktree setup failed (%s) in %s (exit %d):\n%s", hook, cwd, exitErr.ExitCode(), trimmed)
		}
		if trimmed == "" {
			return fmt.Errorf("worktree setup failed (%s) in %s: %w", hook, cwd, err)
		}
		return fmt.Errorf("worktree setup failed (%s) in %s (%v):\n%s", hook, cwd, err, trimmed)
	}
	return nil
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

func evalPhysicalDir(dir string) string {
	if phys, err := filepath.EvalSymlinks(dir); err == nil {
		return phys
	}
	return filepath.Clean(dir)
}

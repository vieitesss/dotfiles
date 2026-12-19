// Package ssh builds non-interactive SSH commands and checks host reachability.
package ssh

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const connectOptions = "-o BatchMode=yes -o ConnectTimeout=10"

// Command returns an ssh exec.Cmd with standard non-interactive options after
// verifying target is non-empty and does not start with "-".
func Command(ctx context.Context, target string, args ...string) (*exec.Cmd, error) {
	if target == "" || strings.HasPrefix(target, "-") {
		return nil, fmt.Errorf("invalid ssh target %q", target)
	}
	cmdArgs := make([]string, 0, 5+len(args))
	cmdArgs = append(cmdArgs, "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", target)
	cmdArgs = append(cmdArgs, args...)
	return exec.CommandContext(ctx, "ssh", cmdArgs...), nil
}

// GitEnv returns the environment for git commands that reach a Host over ssh.
func GitEnv() []string {
	env := append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		env = append(env, "GIT_SSH_COMMAND=ssh "+connectOptions)
	}
	return env
}

// Reachable reports whether target responds to a non-interactive SSH probe.
func Reachable(ctx context.Context, target string) bool {
	cmd, err := Command(ctx, target, "true")
	return err == nil && cmd.Run() == nil
}

// Package ssh builds non-interactive SSH commands and checks host reachability.
package ssh

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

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

// Reachable reports whether target responds to a non-interactive SSH probe.
func Reachable(ctx context.Context, target string) bool {
	cmd, err := Command(ctx, target, "true")
	return err == nil && cmd.Run() == nil
}

// Package ssh checks host reachability over SSH.
package ssh

import (
	"context"
	"os/exec"
	"strings"
)

// Reachable reports whether target responds to a non-interactive SSH probe.
func Reachable(ctx context.Context, target string) bool {
	if target == "" || strings.HasPrefix(target, "-") {
		return false
	}
	cmd := exec.CommandContext(
		ctx,
		"ssh",
		"-n",
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		target,
		"true",
	)
	return cmd.Run() == nil
}

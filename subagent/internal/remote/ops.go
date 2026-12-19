package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"subagent/internal/machines"
	"subagent/internal/ssh"
)

// SSHTarget validates host against machines.toml and returns its ssh target.
func SSHTarget(host string) (string, error) {
	if _, err := exec.LookPath("ssh"); err != nil {
		return "", fmt.Errorf("ssh is not on PATH; %s needs ssh", host)
	}
	hosts, err := machines.Load()
	if err != nil {
		return "", err
	}
	h, ok := machines.Find(hosts, host)
	if !ok {
		return "", fmt.Errorf("unknown host: %s (not a recado ssh machine in machines.toml)", host)
	}
	if h.Kind != "ssh" {
		kind := h.Kind
		if kind == "" {
			kind = "unset"
		}
		return "", fmt.Errorf("host %s is not an ssh machine in recado machines.toml (kind: %s)", host, kind)
	}
	if h.Target == "" || strings.HasPrefix(h.Target, "-") {
		target := h.Target
		if target == "" {
			target = "<empty>"
		}
		return "", fmt.Errorf("host %s has an unusable ssh target: %s", host, target)
	}
	return h.Target, nil
}

// CopyReport copies a non-empty remote report to localPath through a temporary
// file and a rename. It reports false without error when the remote report is
// missing or empty.
func CopyReport(ctx context.Context, host, remotePath, localPath string) (bool, error) {
	if remotePath == "" || localPath == "" {
		return false, nil
	}
	sshTarget, err := SSHTarget(host)
	if err != nil {
		return false, err
	}
	script := buildRemoteScript([]string{remotePath},
		`if [ ! -f "$1" ]; then exit 3; fi; cat "$1"`)
	cmd, err := ssh.Command(ctx, sshTarget, script)
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp("", "subagent-report.*")
	if err != nil {
		return false, fmt.Errorf("cannot create a temporary report file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var errBuf bytes.Buffer
	cmd.Stdout = tmp
	cmd.Stderr = &errBuf
	configureGroupCancel(cmd)
	runErr := cmd.Run()
	closeErr := tmp.Close()
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 3 {
			return false, nil
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return false, fmt.Errorf("ssh %s failed while copying %s: %s", host, remotePath, msg)
		}
		return false, fmt.Errorf("ssh %s failed while copying %s: %w", host, remotePath, runErr)
	}
	if closeErr != nil {
		return false, fmt.Errorf("cannot close temporary report: %w", closeErr)
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		return false, fmt.Errorf("cannot inspect temporary report: %w", err)
	}
	if info.Size() == 0 {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return false, fmt.Errorf("cannot create report directory %s: %w", filepath.Dir(localPath), err)
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		return false, fmt.Errorf("cannot write report to %s: %w", localPath, err)
	}
	cleanup = false
	return true, nil
}

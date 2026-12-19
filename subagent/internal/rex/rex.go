// Package rex wraps the rex CLI for inspecting sessions, windows, and blocks.
package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var blockNotFoundPattern = regexp.MustCompile(`(?i)block target .*not found`)

// ErrWindowNewOutput indicates rex window new exited 0 but its JSON output could not be parsed.
var ErrWindowNewOutput = errors.New("cannot read rex window new output")

// Window identifies one subagent-* Rex window.
type Window struct {
	Label string
	ID    string
}

// AliveStatus reports whether a Rex block's process is running, exited, or unknown.
type AliveStatus int

const (
	StatusRunning AliveStatus = iota
	StatusExited
	StatusUnknown
)

// Client runs commands against the rex CLI binary.
type Client struct {
	BinPath string
}

// Find locates the rex binary on PATH or in REX_BIN_DIR.
func Find() (*Client, error) {
	if p, err := exec.LookPath("rex"); err == nil {
		return &Client{BinPath: p}, nil
	}
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		candidate := filepath.Join(dir, "rex")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return &Client{BinPath: candidate}, nil
		}
	}
	return nil, errors.New("rex not found on PATH or in REX_BIN_DIR")
}

// SubagentWindows returns every Rex window on server whose label starts with "subagent-".
func (c *Client) SubagentWindows(ctx context.Context, server string) []Window {
	out, err := c.run(ctx, server, "ls", "-q")
	if err != nil {
		return nil
	}
	sessions := strings.Fields(string(out))
	var windows []Window
	for _, session := range sessions {
		raw, err := c.run(ctx, server, "window", "ls", "--json", "-s", session)
		if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		var payload struct {
			Windows []struct {
				Label    string `json:"label"`
				WindowID string `json:"window_id"`
			} `json:"windows"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			continue
		}
		for _, w := range payload.Windows {
			if strings.HasPrefix(w.Label, "subagent-") && w.WindowID != "" {
				windows = append(windows, Window{Label: w.Label, ID: w.WindowID})
			}
		}
	}
	return windows
}

// Alive checks whether block's process is still running on server
// and returns its positive child.pid when present.
func (c *Client) Alive(ctx context.Context, server, block string) (AliveStatus, int) {
	raw, stderr, err := c.runWithStderr(ctx, server, "block", "call", "-b", block, "process")
	if err != nil {
		if blockNotFoundPattern.MatchString(stderr) || blockNotFoundPattern.MatchString(string(raw)) {
			return StatusExited, 0
		}
		return StatusUnknown, 0
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return StatusUnknown, 0
	}
	var payload struct {
		LastExit any             `json:"last_exit"`
		Child    json.RawMessage `json:"child"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return StatusUnknown, 0
	}
	status := StatusExited
	if payload.LastExit == nil {
		status = StatusRunning
	}
	if len(payload.Child) == 0 {
		return status, 0
	}
	var child struct {
		PID *int `json:"pid"`
	}
	if err := json.Unmarshal(payload.Child, &child); err != nil || child.PID == nil || *child.PID <= 0 {
		return status, 0
	}
	return status, *child.PID
}

// CloseWindow asks Rex to close window on server.
// It returns combined stdout/stderr (without trailing newlines), the exit code,
// and any non-ExitError execution error.
func (c *Client) CloseWindow(ctx context.Context, server, window string) (string, int, error) {
	cmd := exec.CommandContext(ctx, c.BinPath, c.buildArgs(server, "window", "close", window)...)
	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimRight(string(out), "\r\n")
	if err == nil {
		return trimmed, 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return trimmed, exitErr.ExitCode(), nil
	}
	return trimmed, -1, err
}

// WhoamiSession queries `rex whoami --json` and returns the caller's session_id.
func (c *Client) WhoamiSession(ctx context.Context) (string, error) {
	raw, err := c.run(ctx, "local", "whoami", "--json")
	if err != nil {
		return "", errors.New("rex whoami failed; run from a live Rex terminal")
	}
	var payload struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil || payload.SessionID == "" {
		return "", errors.New("rex whoami did not return a session_id; run from a live Rex terminal")
	}
	return payload.SessionID, nil
}

// EnsureSession returns the session_id of the Rex session matching label (or id)
// on server, creating it in cwd when missing.
func (c *Client) EnsureSession(ctx context.Context, server, label, cwd string) (string, error) {
	raw, err := c.run(ctx, server, "ls", "--json")
	if err != nil {
		return "", fmt.Errorf("cannot find or create the remote Rex session '%s' on %s", label, server)
	}
	if sid := findSessionID(raw, label); sid != "" {
		return sid, nil
	}
	created, err := c.run(ctx, server, "new", label, "-c", cwd, "--json")
	if err != nil {
		return "", fmt.Errorf("cannot find or create the remote Rex session '%s' on %s", label, server)
	}
	var payload struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(created, &payload); err != nil || payload.SessionID == "" {
		return "", fmt.Errorf("cannot find or create the remote Rex session '%s' on %s", label, server)
	}
	return payload.SessionID, nil
}

func findSessionID(raw []byte, label string) string {
	type sessionItem struct {
		Label     string `json:"label"`
		SessionID string `json:"session_id"`
	}
	var list []sessionItem
	var wrapper struct {
		Sessions []sessionItem `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &wrapper); err == nil && wrapper.Sessions != nil {
		list = wrapper.Sessions
	} else if err := json.Unmarshal(raw, &list); err != nil {
		return ""
	}
	for _, s := range list {
		if s.SessionID != "" && (s.Label == label || s.SessionID == label) {
			return s.SessionID
		}
	}
	return ""
}

// WindowNew opens a detached Rex window and returns its window_id and first block_id.
func (c *Client) WindowNew(ctx context.Context, server, session, name, cwd string, command []string) (windowID, blockID string, err error) {
	args := make([]string, 0, len(command)+14)
	if server != "" && server != "local" {
		args = append(args, "-S", server)
	}
	args = append(args,
		"--autostart=false",
		"window", "new",
		"-s", session, name,
		"-c", cwd,
		"--focus=false", "--keep-open", "--shell=none", "--json",
		"--",
	)
	args = append(args, command...)

	cmd := exec.CommandContext(ctx, c.BinPath, args...)
	cmd.WaitDelay = 200 * time.Millisecond
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	if errors.Is(runErr, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		runErr = nil
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return "", "", fmt.Errorf("rex window new canceled: %w", ctx.Err())
		}
		hint := fmt.Sprintf("%s window ls -s %s", c.BinPath, session)
		if server != "" && server != "local" {
			hint = fmt.Sprintf("%s -S %s window ls -s %s", c.BinPath, server, session)
		}
		errMsg := strings.TrimRight(errBuf.String(), "\n")
		if errMsg == "" {
			errMsg = runErr.Error()
		}
		return "", "", fmt.Errorf("rex window new failed: %s\ncheck `%s` for a window named %s and close it before relaunching", errMsg, hint, name)
	}

	raw := strings.TrimSpace(outBuf.String())
	var payload struct {
		WindowID string   `json:"window_id"`
		BlockIDs []string `json:"block_ids"`
	}
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.WindowID == "" || len(payload.BlockIDs) == 0 || payload.BlockIDs[0] == "" {
		return "", "", fmt.Errorf("%w: %s", ErrWindowNewOutput, raw)
	}
	return payload.WindowID, payload.BlockIDs[0], nil
}

// WindowExists asks Rex whether session has a window labelled name.
// It returns an error when Rex cannot answer.
func (c *Client) WindowExists(ctx context.Context, server, session, name string) (bool, error) {
	raw, err := c.run(ctx, server, "window", "ls", "--json", "-s", session)
	if err != nil {
		return false, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return false, nil
	}
	var payload struct {
		Windows []struct {
			Label string `json:"label"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return false, err
	}
	for _, w := range payload.Windows {
		if w.Label == name {
			return true, nil
		}
	}
	return false, nil
}

// CaptureTail returns up to the last n lines of a block's visible text.
func (c *Client) CaptureTail(ctx context.Context, server, block string, n int) string {
	raw, err := c.run(ctx, server, "capture", "-b", block, "--trim", "--unwrap")
	if err != nil {
		return ""
	}
	text := strings.TrimRight(string(raw), "\n")
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (c *Client) buildArgs(server string, args ...string) []string {
	cmdArgs := make([]string, 0, len(args)+3)
	if server != "local" {
		cmdArgs = append(cmdArgs, "-S", server)
	}
	cmdArgs = append(cmdArgs, "--autostart=false")
	cmdArgs = append(cmdArgs, args...)
	return cmdArgs
}

func (c *Client) run(ctx context.Context, server string, args ...string) ([]byte, error) {
	stdout, _, err := c.runWithStderr(ctx, server, args...)
	return stdout, err
}

func (c *Client) runWithStderr(ctx context.Context, server string, args ...string) ([]byte, string, error) {
	cmd := exec.CommandContext(ctx, c.BinPath, c.buildArgs(server, args...)...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return outBuf.Bytes(), errBuf.String(), err
}

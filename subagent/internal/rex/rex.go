// Package rex wraps the rex CLI for inspecting sessions, windows, and blocks.
package rex

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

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

// SubagentWindows returns every Rex window on server (empty for local) whose
// label starts with "subagent-".
func (c *Client) SubagentWindows(ctx context.Context, server string) ([]Window, error) {
	out, err := c.run(ctx, server, "ls", "-q")
	if err != nil {
		return nil, nil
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
	return windows, nil
}

// Alive checks whether block's process is still running on server (empty for local).
func (c *Client) Alive(ctx context.Context, server, block string) AliveStatus {
	raw, err := c.run(ctx, server, "block", "call", "-b", block, "process")
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return StatusUnknown
	}
	var payload struct {
		LastExit any `json:"last_exit"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return StatusUnknown
	}
	if payload.LastExit == nil {
		return StatusRunning
	}
	return StatusExited
}

func (c *Client) run(ctx context.Context, server string, args ...string) ([]byte, error) {
	cmdArgs := make([]string, 0, len(args)+3)
	if server != "" && server != "local" {
		cmdArgs = append(cmdArgs, "-S", server)
	}
	cmdArgs = append(cmdArgs, "--autostart=false")
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(ctx, c.BinPath, cmdArgs...)
	return cmd.Output()
}

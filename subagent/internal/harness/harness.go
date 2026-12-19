// Package harness defines supported agent harnesses, their CLI command builders,
// and their preflight checks.
package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

type spec struct {
	name      string
	command   func(role, model, effort, cwd string) ([]string, error)
	preflight func(ctx context.Context, model string) string
}

var registry = []spec{
	{
		name: "pi",
		command: func(role, model, effort, _ string) ([]string, error) {
			return []string{"pi", "--append-system-prompt", role, "--model", model, "--thinking", effort, "--"}, nil
		},
	},
	{
		name: "agy",
		command: func(_, model, _, cwd string) ([]string, error) {
			settings, err := json.Marshal(struct {
				TrustedWorkspaces []string `json:"trustedWorkspaces"`
			}{
				TrustedWorkspaces: []string{cwd},
			})
			if err != nil {
				return nil, fmt.Errorf("cannot build agy trusted-workspace settings: %w", err)
			}
			return []string{"agy", "--settings", string(settings), "--model", model, "--mode", "auto", "-i"}, nil
		},
		preflight: agyPreflight,
	},
	{
		name: "claude",
		command: func(role, model, effort, _ string) ([]string, error) {
			return []string{"claude", "--append-system-prompt", role, "--model", model, "--effort", effort, "--permission-mode", "auto", "--"}, nil
		},
	},
	{
		name: "opencode",
		command: func(_, model, _, _ string) ([]string, error) {
			return []string{"opencode", "mini", "--model", model, "--prompt"}, nil
		},
	},
}

func lookup(name string) (spec, bool) {
	for _, s := range registry {
		if s.name == name {
			return s, true
		}
	}
	return spec{}, false
}

// Known reports whether name is a registered Harness.
func Known(name string) bool {
	_, ok := lookup(name)
	return ok
}

// Names formats the registered Harness names as a human-readable list.
func Names() string {
	if len(registry) == 0 {
		return ""
	}
	if len(registry) == 1 {
		return registry[0].name
	}
	names := make([]string, len(registry))
	for i, s := range registry {
		names[i] = s.name
	}
	return strings.Join(names[:len(names)-1], ", ") + ", or " + names[len(names)-1]
}

// Command builds the agent CLI invocation for the named Harness.
func Command(name, role, model, effort, cwd string) ([]string, error) {
	s, ok := lookup(name)
	if !ok {
		return nil, fmt.Errorf("--harness takes %s, not %s", Names(), name)
	}
	return s.command(role, model, effort, cwd)
}

// Preflight runs any pre-launch check for the named Harness and model, returning
// a failure reason or "" if ready.
func Preflight(ctx context.Context, name, model string) string {
	s, ok := lookup(name)
	if !ok || s.preflight == nil {
		return ""
	}
	return s.preflight(ctx, model)
}

func agyPreflight(ctx context.Context, model string) string {
	cmd := exec.CommandContext(ctx, "agy", "usage")
	out, err := cmd.CombinedOutput()
	if err != nil {
		line := firstNonEmptyLine(string(out))
		if line == "" {
			line = err.Error()
		}
		return "agy usage failed: " + line
	}
	family := strings.ToLower(strings.SplitN(model, "-", 2)[0])
	for _, row := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		cols := strings.SplitN(row, "\t", 4)
		var group, metric, remaining string
		if len(cols) > 0 {
			group = cols[0]
		}
		if len(cols) > 1 {
			metric = cols[1]
		}
		if len(cols) > 2 {
			remaining = cols[2]
		}
		if strings.Contains(strings.ToLower(group), family) &&
			strings.Contains(strings.ToLower(metric), "limit remaining") &&
			strings.TrimSpace(remaining) == "0%" {
			return fmt.Sprintf("agy quota exhausted: %s %s", group, metric)
		}
	}
	return ""
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

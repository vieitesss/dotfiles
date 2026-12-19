// Package recado wraps the recado CLI for caller identity, inbox completion, agent idle, and acks.
package recado

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"

	"subagent/internal/util"
)

const whoamiErr = "recado whoami cannot identify the caller; run recado skill setup and restart the session"

// Whoami returns the caller's recado address.
func Whoami(ctx context.Context) (string, error) {
	if _, err := exec.LookPath("recado"); err != nil {
		return "", errors.New("recado is not on PATH; install it and run recado skill setup")
	}
	out, err := exec.CommandContext(ctx, "recado", "whoami").Output()
	if err != nil {
		return "", errors.New(whoamiErr)
	}
	caller := strings.TrimSpace(string(out))
	if caller == "" {
		return "", errors.New(whoamiErr)
	}
	return caller, nil
}

type inboxResponse struct {
	Messages []struct {
		Envelope struct {
			From string `json:"from"`
			Kind string `json:"kind"`
			Meta struct {
				Report string `json:"report"`
			} `json:"meta"`
		} `json:"envelope"`
	} `json:"messages"`
}

type agentsResponse struct {
	Agents []struct {
		ID      string `json:"id"`
		Address string `json:"address"`
		Name    string `json:"name"`
		State   string `json:"state"`
	} `json:"agents"`
}

// Completed checks `recado inbox --peek --as <caller> --json` for a completion
// message from name or referencing report without claiming messages.
func Completed(ctx context.Context, caller, name, report string) bool {
	out, err := exec.CommandContext(ctx, "recado", "inbox", "--peek", "--as", inboxCaller(caller), "--json").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return inboxComplete(out, name, report)
}

func inboxCaller(caller string) string {
	rest, ok := strings.CutPrefix(caller, "recado+upstream://")
	if !ok {
		return caller
	}
	if _, id, ok := strings.Cut(rest, "/"); ok && id != "" {
		return "recado://local/" + id
	}
	return caller
}

func inboxComplete(raw []byte, name, report string) bool {
	var resp inboxResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false
	}
	for _, msg := range resp.Messages {
		from := msg.Envelope.From
		if from != name && !strings.HasSuffix(from, "/"+name) {
			continue
		}
		if msg.Envelope.Kind == "complete" || (report != "" && msg.Envelope.Meta.Report == report) {
			return true
		}
	}
	return false
}

// Idle checks `recado agents --json` for whether name's state is "idle".
func Idle(ctx context.Context, name, host string) bool {
	args := []string{"agents", "--json"}
	if host != "" && host != "local" {
		args = append(args, "--machine", host)
	}
	out, err := exec.CommandContext(ctx, "recado", args...).Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return false
	}
	return agentIdle(out, name)
}

func agentIdle(raw []byte, name string) bool {
	var resp agentsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false
	}
	for _, a := range resp.Agents {
		if (a.Name == name || a.ID == name || a.Address == name || strings.HasSuffix(a.Address, "/"+name)) && a.State == "idle" {
			return true
		}
	}
	return false
}

// Ack sends an ack to address and returns the error output's first non-empty line.
func Ack(ctx context.Context, address string) error {
	out, err := exec.CommandContext(ctx, "recado", "send", address, "ack").CombinedOutput()
	if err == nil {
		return nil
	}
	line := util.FirstNonEmptyLine(string(out))
	if line == "" {
		line = err.Error()
	}
	return errors.New(line)
}

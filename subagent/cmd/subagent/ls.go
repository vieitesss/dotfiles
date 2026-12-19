package main

import (
	"context"
	"fmt"
	"io"
	"sync"

	"subagent/internal/machines"
	"subagent/internal/rex"
	"subagent/internal/ssh"
	"subagent/internal/state"
)

func runLS(ctx context.Context, out io.Writer) error {
	rexClient, err := rex.Find()
	if err != nil {
		return err
	}

	store := state.DefaultStore()
	records, err := store.List()
	if err != nil {
		return err
	}

	allHosts, err := machines.Load()
	if err != nil {
		return err
	}

	var sshHosts []machines.Host
	for _, h := range allHosts {
		if looked, ok := machines.Lookup(allHosts, h.Name); ok && looked.Kind == "ssh" {
			sshHosts = append(sshHosts, looked)
		}
	}

	tracked := make(map[string]map[string]bool)
	for _, rec := range records {
		if tracked[rec.Host] == nil {
			tracked[rec.Host] = make(map[string]bool)
		}
		tracked[rec.Host][rec.Window] = true
	}

	statuses := make([]rex.AliveStatus, len(records))
	var localUntracked []rex.Window
	type hostResult struct {
		unreachable bool
		windows     []rex.Window
	}
	remoteResults := make([]hostResult, len(sshHosts))

	var wg sync.WaitGroup

	for i, rec := range records {
		wg.Add(1)
		go func(idx int, r state.Record) {
			defer wg.Done()
			server := ""
			if r.Host != "local" {
				server = r.Host
			}
			statuses[idx] = rexClient.Alive(ctx, server, r.Block)
		}(i, rec)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		localUntracked = rexClient.SubagentWindows(ctx, "")
	}()

	for i, h := range sshHosts {
		wg.Add(1)
		go func(idx int, host machines.Host) {
			defer wg.Done()
			if !host.IsSSH() || !ssh.Reachable(ctx, host.Target) {
				remoteResults[idx] = hostResult{unreachable: true}
				return
			}
			remoteResults[idx] = hostResult{windows: rexClient.SubagentWindows(ctx, host.Name)}
		}(i, h)
	}

	wg.Wait()

	reachable := make(map[string]bool, len(sshHosts))
	for i, h := range sshHosts {
		reachable[h.Name] = !remoteResults[i].unreachable
	}

	for i, rec := range records {
		alive := statuses[i] == rex.StatusRunning ||
			(statuses[i] == rex.StatusUnknown && rec.Host != "local" && !reachable[rec.Host])
		if !alive {
			continue
		}
		note := ""
		if !rec.BriefRead {
			note = "brief unread"
		}
		if err := printRecordRow(
			out,
			rec.Name,
			fallbackDash(stageLabel(rec.Stage, rec.Axis)),
			fallbackDash(rec.Item),
			rec.Window,
			fallbackDash(rec.Caller),
			fallbackDash(rec.CWD),
			note,
			rec.Host,
		); err != nil {
			return err
		}
	}

	if err := printUntracked(out, "local", localUntracked, tracked["local"]); err != nil {
		return err
	}

	for i, h := range sshHosts {
		res := remoteResults[i]
		if res.unreachable {
			if _, err := fmt.Fprintf(out, "%s unreachable\n", h.Name); err != nil {
				return err
			}
			continue
		}
		if err := printUntracked(out, h.Name, res.windows, tracked[h.Name]); err != nil {
			return err
		}
	}

	return nil
}

func printUntracked(out io.Writer, host string, windows []rex.Window, tracked map[string]bool) error {
	for _, w := range windows {
		if tracked[w.ID] {
			continue
		}
		if err := printRecordRow(out, w.Label, "-", "-", w.ID, "-", "-", "untracked", host); err != nil {
			return err
		}
	}
	return nil
}

func printRecordRow(out io.Writer, name, stage, item, window, caller, cwd, note, host string) error {
	if host == "" {
		host = "local"
	}
	if note != "" {
		_, err := fmt.Fprintf(out, "%-26s %-14s %-18s %-10s %s  %s  %s  %s\n",
			name, stage, item, window, caller, cwd, note, host)
		return err
	}
	_, err := fmt.Fprintf(out, "%-26s %-14s %-18s %-10s %s  %s  %s\n",
		name, stage, item, window, caller, cwd, host)
	return err
}

func stageLabel(stage, axis string) string {
	if stage != "" && axis != "" {
		return stage + " " + axis
	}
	return stage
}

func fallbackDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

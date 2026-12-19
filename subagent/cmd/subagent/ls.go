package main

import (
	"context"
	"fmt"
	"io"
	"sync"

	"github.com/vieitesprefapp/dotfiles/subagent/internal/machines"
	"github.com/vieitesprefapp/dotfiles/subagent/internal/rex"
	"github.com/vieitesprefapp/dotfiles/subagent/internal/ssh"
	"github.com/vieitesprefapp/dotfiles/subagent/internal/state"
)

type hostProbe struct {
	hostsByName map[string]machines.Host
	mu          sync.Mutex
	calls       map[string]*reachCall
}

type reachCall struct {
	done chan struct{}
	ok   bool
}

func newHostProbe(hosts []machines.Host) *hostProbe {
	byName := make(map[string]machines.Host, len(hosts))
	for _, h := range hosts {
		if _, exists := machines.Lookup(hosts, h.Name); exists {
			byName[h.Name] = h
		}
	}
	return &hostProbe{
		hostsByName: byName,
		calls:       make(map[string]*reachCall),
	}
}

func (p *hostProbe) reachable(ctx context.Context, name string) bool {
	h, ok := p.hostsByName[name]
	if !ok || !h.IsSSH() {
		return false
	}

	p.mu.Lock()
	call, exists := p.calls[name]
	if !exists {
		call = &reachCall{done: make(chan struct{})}
		p.calls[name] = call
		p.mu.Unlock()
		call.ok = ssh.Reachable(ctx, h.Target)
		close(call.done)
		return call.ok
	}
	p.mu.Unlock()

	<-call.done
	return call.ok
}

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

	allHosts, err := machines.LoadDefault()
	if err != nil {
		return err
	}

	var sshHosts []machines.Host
	for _, h := range allHosts {
		if looked, ok := machines.Lookup(allHosts, h.Name); ok && looked.Kind == "ssh" {
			sshHosts = append(sshHosts, looked)
		}
	}

	probe := newHostProbe(allHosts)

	tracked := make(map[string]map[string]bool)
	for _, rec := range records {
		if tracked[rec.Host] == nil {
			tracked[rec.Host] = make(map[string]bool)
		}
		tracked[rec.Host][rec.Window] = true
	}

	alive := make([]bool, len(records))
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
			status := rexClient.Alive(ctx, server, r.Block)
			switch status {
			case rex.StatusRunning:
				alive[idx] = true
			case rex.StatusUnknown:
				if r.Host != "local" && !probe.reachable(ctx, r.Host) {
					alive[idx] = true
				}
			}
		}(i, rec)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		wins, _ := rexClient.SubagentWindows(ctx, "")
		localUntracked = wins
	}()

	for i, h := range sshHosts {
		wg.Add(1)
		go func(idx int, host machines.Host) {
			defer wg.Done()
			if !probe.reachable(ctx, host.Name) {
				remoteResults[idx] = hostResult{unreachable: true}
				return
			}
			wins, _ := rexClient.SubagentWindows(ctx, host.Name)
			remoteResults[idx] = hostResult{windows: wins}
		}(i, h)
	}

	wg.Wait()

	for i, rec := range records {
		if !alive[i] {
			continue
		}
		note := ""
		if !rec.BriefRead {
			note = "brief unread"
		}
		if err := printRecordRow(
			out,
			rec.Name,
			fallbackDash(rec.Stage),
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

func fallbackDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

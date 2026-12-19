package main

import (
	"os/exec"

	"subagent/internal/machines"
	"subagent/internal/state"
)

// resolveTarget maps a window ID, Subagent name, or recado://HOST/<name> target
// to its persisted state record and file path.
func resolveTarget(store *state.Store, target string) (state.Record, string, bool, error) {
	return store.Resolve(target, func(host string) bool {
		if _, err := exec.LookPath("ssh"); err != nil {
			return false
		}
		hosts, err := machines.Load()
		if err != nil {
			return false
		}
		h, ok := machines.Lookup(hosts, host)
		return ok && h.Kind == "ssh"
	})
}

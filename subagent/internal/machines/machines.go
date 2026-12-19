// Package machines parses recado's machines.toml configuration.
package machines

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"subagent/internal/state"
)

// Host describes one [machines.<name>] entry in machines.toml.
type Host struct {
	Name   string
	Kind   string
	Target string
}

// SSHHosts returns every configured ssh host with a non-empty target in file order.
func SSHHosts() ([]Host, error) {
	allHosts, err := Load()
	if err != nil {
		return nil, err
	}
	var sshHosts []Host
	for _, h := range allHosts {
		if h.Kind == "ssh" && h.Target != "" {
			sshHosts = append(sshHosts, h)
		}
	}
	return sshHosts, nil
}

// Load reads [machines.<name>] entries from recado's machines.toml in file order.
// A missing file returns an empty slice and nil error.
func Load() ([]Host, error) {
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(state.ResolveHome(), ".config")
	}
	f, err := os.Open(filepath.Join(cfg, "recado", "machines.toml"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var hosts []Host
	indexByName := map[string]int{}
	currentIdx := -1

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(stripComment(scanner.Text()))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			header := strings.TrimSpace(line[1 : len(line)-1])
			if strings.HasPrefix(header, "machines.") {
				name := strings.TrimSpace(strings.TrimPrefix(header, "machines."))
				if name != "" {
					if idx, exists := indexByName[name]; exists {
						currentIdx = idx
					} else {
						hosts = append(hosts, Host{Name: name})
						currentIdx = len(hosts) - 1
						indexByName[name] = currentIdx
					}
					continue
				}
			}
			currentIdx = -1
			continue
		}

		if currentIdx < 0 {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = unquoteTOML(strings.TrimSpace(val))
		switch key {
		case "kind":
			hosts[currentIdx].Kind = val
		case "target":
			hosts[currentIdx].Target = val
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return hosts, nil
}

// Find returns the Host entry matching name, regardless of whether kind/target are set.
func Find(hosts []Host, name string) (Host, bool) {
	for _, h := range hosts {
		if h.Name == name {
			return h, true
		}
	}
	return Host{}, false
}

// Lookup finds a host by name and ensures it has both kind and target set.
func Lookup(hosts []Host, name string) (Host, bool) {
	h, ok := Find(hosts, name)
	if !ok {
		return Host{}, false
	}
	return h, h.Kind != "" && h.Target != ""
}

func stripComment(line string) string {
	var inSingle, inDouble, escaped bool
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
		} else if c == '\'' && !inDouble {
			inSingle = !inSingle
		} else if c == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func unquoteTOML(val string) string {
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			return val[1 : len(val)-1]
		}
	}
	return val
}

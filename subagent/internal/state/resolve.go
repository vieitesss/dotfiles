package state

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type storedRecord struct {
	rec  Record
	path string
}

// ParseRecadoTarget parses a recado://HOST/<name> target.
// It returns ok=false if target is empty or starts with recado:// with an invalid shape.
func ParseRecadoTarget(target string) (host, name string, isRecado bool, ok bool) {
	if !strings.HasPrefix(target, "recado://") {
		return "", target, false, target != ""
	}
	rest := strings.TrimPrefix(target, "recado://")
	h, n, hasSlash := strings.Cut(rest, "/")
	if !hasSlash || h == "" || n == "" || strings.HasSuffix(n, "/") {
		return "", "", true, false
	}
	return h, n, true, true
}

// Resolve finds the Record and state file path matching target, which may be an
// exact window ID, a Subagent name, or a recado://HOST/<name> address.
// sshHostKnown validates non-local hosts in recado:// addresses.
func (s *Store) Resolve(target string, sshHostKnown func(host string) bool) (Record, string, bool, error) {
	host, name, isRecado, ok := ParseRecadoTarget(target)
	if !ok {
		return Record{}, "", false, nil
	}

	explicitHost := ""
	if isRecado {
		if host == "local" {
			explicitHost = "local"
		} else if sshHostKnown != nil && sshHostKnown(host) {
			explicitHost = host
		} else {
			return Record{}, "", false, nil
		}
	}

	items, err := s.listWithPaths()
	if err != nil {
		return Record{}, "", false, err
	}

	if !isRecado {
		for _, item := range items {
			if explicitHost != "" && item.rec.Host != explicitHost {
				continue
			}
			if item.rec.Window == target {
				return item.rec, item.path, true, nil
			}
		}
	}

	for _, item := range items {
		if explicitHost != "" && item.rec.Host != explicitHost {
			continue
		}
		if item.rec.Name == name {
			return item.rec, item.path, true, nil
		}
	}

	return Record{}, "", false, nil
}

// RemoveFile deletes a state record file, ignoring os.ErrNotExist.
func RemoveFile(path string) error {
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) listWithPaths() ([]storedRecord, error) {
	entries, err := os.ReadDir(s.windowsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var items []storedRecord
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(s.windowsDir, entry.Name())
		rec, ok := readValidRecord(path)
		if !ok {
			continue
		}
		items = append(items, storedRecord{rec: rec, path: path})
	}

	sort.Slice(items, func(i, j int) bool {
		a, b := items[i].rec, items[j].rec
		if !a.LaunchTime.Equal(b.LaunchTime) {
			return a.LaunchTime.Before(b.LaunchTime)
		}
		if a.Window != b.Window {
			return a.Window < b.Window
		}
		return a.Host < b.Host
	})
	return items, nil
}

// Package state manages per-window Subagent JSON records and the launch lock.
package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SchemaVersion is the supported window state JSON schema version.
const SchemaVersion = 1

// Record represents one Subagent's persisted state.
type Record struct {
	Version      int       `json:"version"`
	Window       string    `json:"window"`
	Block        string    `json:"block"`
	Name         string    `json:"name"`
	Stage        string    `json:"stage"`
	Axis         string    `json:"axis,omitempty"`
	Item         string    `json:"item"`
	Caller       string    `json:"caller"`
	CWD          string    `json:"cwd"`
	Host         string    `json:"host"`
	Report       string    `json:"report"`
	RemoteReport string    `json:"remote_report,omitempty"`
	LaunchTime   time.Time `json:"launch_time"`
	BriefRead    bool      `json:"brief_read"`
}

// Store reads and writes per-window state files under an XDG state directory.
type Store struct {
	windowsDir string
}

// ResolveHome returns the user's home directory, preferring $HOME.
func ResolveHome() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// SubagentHome returns the subagent state root directory, falling back to
// $HOME/.local/state/subagent when XDG_STATE_HOME is unset or relative.
func SubagentHome() string {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "subagent")
	}
	return filepath.Join(ResolveHome(), ".local", "state", "subagent")
}

// DefaultStore returns a Store using the resolved XDG state directory.
func DefaultStore() *Store {
	return NewStore(filepath.Join(SubagentHome(), "windows"))
}

// NewStore returns a Store rooted at windowsDir.
func NewStore(windowsDir string) *Store {
	return &Store{windowsDir: windowsDir}
}

// WindowFileName maps a window ID to its SHA-256 hex filename.
func WindowFileName(windowID string) string {
	sum := sha256.Sum256([]byte(windowID))
	return hex.EncodeToString(sum[:]) + ".json"
}

// Write persists rec atomically to its window state file.
func (s *Store) Write(rec Record) error {
	if rec.Window == "" {
		return errors.New("window id is required")
	}
	if rec.Name == "" {
		return errors.New("subagent name is required")
	}
	rec.Version = SchemaVersion
	if rec.Host == "" {
		rec.Host = "local"
	}
	if rec.LaunchTime.IsZero() {
		rec.LaunchTime = time.Now().UTC()
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("marshal state record: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(filepath.Join(s.windowsDir, WindowFileName(rec.Window)), data)
}

// MarkBriefRead updates brief_read=true for the matching window record if present.
func (s *Store) MarkBriefRead(windowID string) error {
	rec, ok, err := s.FindByWindow(windowID)
	if err != nil || !ok {
		return err
	}
	rec.BriefRead = true
	return s.Write(rec)
}

// FindByWindow returns the state record at windowID's canonical path.
func (s *Store) FindByWindow(windowID string) (Record, bool, error) {
	if windowID == "" {
		return Record{}, false, nil
	}
	canonical := filepath.Join(s.windowsDir, WindowFileName(windowID))
	rec, ok := readValidRecord(canonical)
	if !ok || rec.Window != windowID {
		return Record{}, false, nil
	}
	return rec, true, nil
}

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
	} else if rec, found, err := s.FindByWindow(target); err != nil {
		return Record{}, "", false, err
	} else if found {
		return rec, filepath.Join(s.windowsDir, WindowFileName(target)), true, nil
	}

	items, err := s.listEntries()
	if err != nil {
		return Record{}, "", false, err
	}

	if !isRecado {
		for _, item := range items {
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

// List returns every valid JSON state record in the windows directory, ignoring
// non-record files such as legacy flat files or malformed JSON.
func (s *Store) List() ([]Record, error) {
	items, err := s.listEntries()
	if err != nil {
		return nil, err
	}
	recs := make([]Record, len(items))
	for i, item := range items {
		recs[i] = item.rec
	}
	return recs, nil
}

func (s *Store) listEntries() ([]storedRecord, error) {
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

func readValidRecord(path string) (Record, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Record{}, false
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Record{}, false
	}
	var rec Record
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return Record{}, false
	}
	if rec.Version != SchemaVersion || rec.Window == "" || rec.Name == "" {
		return Record{}, false
	}
	if rec.Host == "" {
		rec.Host = "local"
	}
	return rec, true
}

func writeFileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

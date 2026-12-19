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
	Branch       string    `json:"branch,omitempty"`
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

// WindowsDir returns the directory holding per-window JSON files.
func (s *Store) WindowsDir() string {
	return s.windowsDir
}

// WindowFileName maps a window ID to an injective, filesystem-safe filename.
// Including the SHA-256 digest prevents collisions across punctuation and
// case-insensitive filesystems such as APFS.
func WindowFileName(windowID string) string {
	sum := sha256.Sum256([]byte(windowID))
	digest := hex.EncodeToString(sum[:])

	var prefix strings.Builder
	for _, r := range strings.ToLower(windowID) {
		if prefix.Len() >= 32 {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			if prefix.Len() == 0 && r == '.' {
				continue
			}
			prefix.WriteRune(r)
		} else {
			prefix.WriteByte('_')
		}
	}
	if prefix.Len() == 0 {
		return "w-" + digest + ".json"
	}
	return prefix.String() + "-" + digest + ".json"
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

// FindByWindow returns the state record for windowID, checking its canonical path
// first and falling back to scanning records in the directory.
func (s *Store) FindByWindow(windowID string) (Record, bool, error) {
	if windowID == "" {
		return Record{}, false, nil
	}
	canonical := filepath.Join(s.windowsDir, WindowFileName(windowID))
	if rec, ok := readValidRecord(canonical); ok && rec.Window == windowID {
		return rec, true, nil
	}
	recs, err := s.List()
	if err != nil {
		return Record{}, false, err
	}
	for _, rec := range recs {
		if rec.Window == windowID {
			return rec, true, nil
		}
	}
	return Record{}, false, nil
}

// List returns every valid JSON state record in the windows directory, ignoring
// non-record files such as legacy flat files or malformed JSON.
func (s *Store) List() ([]Record, error) {
	entries, err := os.ReadDir(s.windowsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var recs []Record
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		rec, ok := readValidRecord(filepath.Join(s.windowsDir, entry.Name()))
		if !ok {
			continue
		}
		recs = append(recs, rec)
	}

	sort.Slice(recs, func(i, j int) bool {
		if !recs[i].LaunchTime.Equal(recs[j].LaunchTime) {
			return recs[i].LaunchTime.Before(recs[j].LaunchTime)
		}
		if recs[i].Window != recs[j].Window {
			return recs[i].Window < recs[j].Window
		}
		return recs[i].Host < recs[j].Host
	})
	return recs, nil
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

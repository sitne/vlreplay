// Package titles persists user-assigned replay titles ("replay_titles.json"),
// mirroring the reference Python backend's title store: a flat map of
// replay id -> title that supplements the synthesized library titles.
package titles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sitne/vlreplay/internal/library"
)

// MaxTitleLen caps a stored title at 120 characters (code points).
const MaxTitleLen = 120

// fileName is the JSON file inside DataDir holding the overrides.
const fileName = "replay_titles.json"

// Store is a concurrency-safe, atomically written title override map.
type Store struct {
	mu   sync.RWMutex
	path string
}

// NewStore creates a title store at <dataDir>/replay_titles.json.
func NewStore(dataDir string) *Store {
	return &Store{path: filepath.Join(dataDir, fileName)}
}

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }

// normalizeTitle collapses runs of whitespace to a single space, trims the
// result, and caps it at MaxTitleLen characters.
func normalizeTitle(raw string) string {
	clean := strings.Join(strings.FieldsFunc(raw, unicode.IsSpace), " ")
	clean = strings.TrimSpace(clean)
	if utf8.RuneCountInString(clean) > MaxTitleLen {
		clean = strings.TrimRight(string([]rune(clean)[:MaxTitleLen]), " ")
	}
	return clean
}

// loadLocked reads the map from disk, tolerating a missing, corrupt, or
// non-object file by returning an empty map. The caller must hold s.mu.
func (s *Store) loadLockedStrict() (map[string]string, error) {
	out := map[string]string{}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return out, nil
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		// Quarantine the unreadable file and start over. Refusing to write kept
		// every override invisible and every rename failing, with no way out of
		// the state through the app; the original bytes are kept beside it for
		// inspection instead of being silently destroyed.
		if qerr := quarantineFile(s.path); qerr != nil {
			return nil, fmt.Errorf("corrupt %s (refusing to overwrite): %w", fileName, err)
		}
		return out, nil
	}
	for k, v := range decoded {
		str, ok := v.(string)
		if !ok {
			continue
		}
		if clean := normalizeTitle(str); clean != "" {
			out[k] = clean
		}
	}
	return out, nil
}

// quarantineFile renames an unreadable titles file aside, so the next write
// starts clean and the user keeps the original bytes. A failed rename leaves the
// caller refusing to overwrite rather than destroying the file.
func quarantineFile(path string) error {
	backup := path + ".corrupt-" + time.Now().UTC().Format("20060102T150405")
	return os.Rename(path, backup)
}

func (s *Store) loadLocked() map[string]string {
	out, err := s.loadLockedStrict()
	if err != nil {
		return map[string]string{}
	}
	return out
}

// List returns a copy of every stored title override.
func (s *Store) List() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	stored := s.loadLocked()
	out := make(map[string]string, len(stored))
	for k, v := range stored {
		out[k] = v
	}
	return out
}

// Get returns the override for id, or "" when there is none.
func (s *Store) Get(id string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked()[id]
}

// Set stores title for id. An empty or whitespace-only title removes the
// override instead and reports "". Invalid ids are rejected.
func (s *Store) Set(id, title string) (string, error) {
	if err := library.ValidateID(id); err != nil {
		return "", err
	}
	clean := normalizeTitle(title)

	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.loadLockedStrict()
	if err != nil {
		return "", err
	}
	if clean == "" {
		if _, ok := stored[id]; !ok {
			return "", nil
		}
		delete(stored, id)
	} else {
		stored[id] = clean
	}
	if err := s.writeLocked(stored); err != nil {
		return "", err
	}
	return clean, nil
}

// Delete removes the override for id and reports whether one existed.
func (s *Store) Delete(id string) (bool, error) {
	if err := library.ValidateID(id); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	stored, err := s.loadLockedStrict()
	if err != nil {
		return false, err
	}
	if _, ok := stored[id]; !ok {
		return false, nil
	}
	delete(stored, id)
	if err := s.writeLocked(stored); err != nil {
		return false, err
	}
	return true, nil
}

// writeLocked atomically replaces the backing file with dir/`replay_titles.json`
// via a temp file in the same directory plus rename. The caller must hold s.mu.
func (s *Store) writeLocked(stored map[string]string) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')

	tmp, err := os.CreateTemp(dir, "."+fileName+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if _, err := tmp.Write(encoded); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Replay IDs may contain dots (vlrr derives "match.v1-abcdef01" from "match.v1.vrf"),
// but must still be a single safe path segment under DataDir/sessions.
var safeIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// isWindowsReservedName reports whether the part of id before the first dot is a
// Windows reserved device name (e.g. "CON", "CON.txt", "lpt1.backup").
func isWindowsReservedName(id string) bool {
	stem := id
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}

// TacticalAnnotation matches the canvas whiteboard stroke shape stored per round.
type TacticalAnnotation struct {
	ID     string       `json:"id"`
	Kind   string       `json:"kind"` // "pen" (freehand) | "arrow" (straight) | "ruler"
	Color  string       `json:"color"`
	Points [][2]float64 `json:"points"`

	// Version 2 parameters (annotations.go). V is 0 in a v1 mark and
	// AnnotationVersion once normalized; the fields are additive, so an older
	// reader still draws the geometry.
	V        int              `json:"v,omitempty"`
	Width    float64          `json:"width,omitempty"`
	Style    *AnnotationStyle `json:"style,omitempty"`
	Label    string           `json:"label,omitempty"`
	PresetID string           `json:"presetId,omitempty"`
}

// RulerMeasurement matches a tactical distance measurement on the map.
type RulerMeasurement struct {
	Start [2]float64 `json:"start"`
	End   [2]float64 `json:"end"`
}

// RoundDrawing holds tactical whiteboard drawings for one round key (e.g. "0", "1").
//
// Annotations is the one home for every mark a round carries, the ruler
// included (a mark of kind "ruler", ruler.go). Ruler is the v1 ruler slot: it is
// read for compatibility — NormalizeDrawing turns it into a ruler mark and
// clears it — and never written, so the field stays omitempty and a saved round
// carries no ruler key. The Web/WASM viewer still reads it.
type RoundDrawing struct {
	Annotations []TacticalAnnotation `json:"annotations"`
	Ruler       *RulerMeasurement    `json:"ruler,omitempty"`
}

// Hypothesis stores a coach hypothesis entry tied to a round or timestamp.
type Hypothesis struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"` // "unverified" | "supported" | "refuted"
	RoundNum *int   `json:"roundNum,omitempty"`
	TimeMs   *int64 `json:"timeMs,omitempty"`
	Notes    string `json:"notes,omitempty"`
}

// NoteAnnotation stores a timestamped coach note.
type NoteAnnotation struct {
	ID       string   `json:"id"`
	RoundNum int      `json:"roundNum"`
	TimeMs   int64    `json:"timeMs"`
	Text     string   `json:"text"`
	Tags     []string `json:"tags,omitempty"`
}

// IconScales persists user icon size preferences.
type IconScales struct {
	Player  float64 `json:"player"`
	Ability float64 `json:"ability"`
}

// SessionData stores all persistent user review data for one replay.
type SessionData struct {
	ReplayID    string                  `json:"replayId"`
	UpdatedAt   string                  `json:"updatedAt"`
	CustomNames map[string]string       `json:"customNames"`
	IconScales  IconScales              `json:"iconScales"`
	Drawings    map[string]RoundDrawing `json:"drawings"`
	Hypotheses  []Hypothesis            `json:"hypotheses"`
	Annotations []NoteAnnotation        `json:"annotations"`
}

// Store persists per-replay SessionData files atomically under DataDir/sessions.
type Store struct {
	mu  sync.Mutex
	dir string
}

// NewStore creates a session store rooted at dataDir/sessions.
func NewStore(dataDir string) *Store {
	return &Store{dir: filepath.Join(dataDir, "sessions")}
}

// ValidateID verifies that replayID cannot traverse paths or escape the sessions directory.
// Dots are accepted, but hidden/dot-only names, "..", trailing dots, separators,
// whitespace, and Windows reserved device names are rejected.
func ValidateID(id string) error {
	if !safeIDRe.MatchString(id) {
		return errors.New("invalid replay id")
	}
	if strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") || strings.Contains(id, "..") {
		return errors.New("invalid replay id")
	}
	if isWindowsReservedName(id) {
		return errors.New("invalid replay id")
	}
	return nil
}

func defaultSession(replayID string) SessionData {
	return SessionData{
		ReplayID:    replayID,
		UpdatedAt:   time.Now().UTC().Format(time.RFC3339),
		CustomNames: map[string]string{},
		IconScales:  IconScales{Player: 1, Ability: 1},
		Drawings:    map[string]RoundDrawing{},
		Hypotheses:  []Hypothesis{},
		Annotations: []NoteAnnotation{},
	}
}

func normalizeSession(replayID string, s *SessionData) {
	s.ReplayID = replayID
	if s.CustomNames == nil {
		s.CustomNames = map[string]string{}
	}
	if s.Drawings == nil {
		s.Drawings = map[string]RoundDrawing{}
	}
	for key := range s.Drawings {
		drawing := s.Drawings[key]
		NormalizeDrawing(&drawing)
		s.Drawings[key] = drawing
	}
	if s.Hypotheses == nil {
		s.Hypotheses = []Hypothesis{}
	}
	if s.Annotations == nil {
		s.Annotations = []NoteAnnotation{}
	}
	if s.IconScales.Player <= 0 {
		s.IconScales.Player = 1
	}
	if s.IconScales.Ability <= 0 {
		s.IconScales.Ability = 1
	}
}

func (s *Store) pathFor(replayID string) (string, error) {
	if err := ValidateID(replayID); err != nil {
		return "", err
	}
	p := filepath.Join(s.dir, replayID+".json")
	rel, err := filepath.Rel(s.dir, p)
	if err != nil || rel == ".." || filepath.Dir(rel) != "." {
		return "", errors.New("invalid session path")
	}
	return p, nil
}

// Get loads persisted SessionData or returns a clean default struct if none exists yet.
func (s *Store) Get(replayID string) (SessionData, error) {
	p, err := s.pathFor(replayID)
	if err != nil {
		return SessionData{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return defaultSession(replayID), nil
	}
	if err != nil {
		return SessionData{}, err
	}

	var data SessionData
	if err := json.Unmarshal(raw, &data); err != nil {
		return SessionData{}, fmt.Errorf("corrupt session file %s: %w", filepath.Base(p), err)
	}
	normalizeSession(replayID, &data)
	return data, nil
}

// Save atomically writes SessionData to disk via temp file + rename.
func (s *Store) Save(replayID string, data SessionData) (SessionData, error) {
	p, err := s.pathFor(replayID)
	if err != nil {
		return SessionData{}, err
	}

	normalizeSession(replayID, &data)
	data.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return SessionData{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return SessionData{}, err
	}
	tmp, err := os.CreateTemp(s.dir, replayID+".*.tmp")
	if err != nil {
		return SessionData{}, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(encoded); err != nil {
		cleanup()
		return SessionData{}, err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return SessionData{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return SessionData{}, err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		_ = os.Remove(tmpPath)
		return SessionData{}, err
	}
	return data, nil
}

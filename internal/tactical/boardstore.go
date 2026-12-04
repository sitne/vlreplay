package tactical

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// BoardStore persists StratBoards as JSON files under <dataDir>/stratboards/.
type BoardStore struct {
	dir string
}

// NewBoardStore returns a BoardStore rooted at <dataDir>/stratboards.
func NewBoardStore(dataDir string) *BoardStore {
	return &BoardStore{dir: filepath.Join(dataDir, "stratboards")}
}

func (s *BoardStore) pathFor(id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return "", errors.New("invalid strat board id")
	}
	return filepath.Join(s.dir, id+".json"), nil
}

// Save writes b atomically to disk after normalizing it.
func (s *BoardStore) Save(b *StratBoard) error {
	if b == nil {
		return errors.New("nil strat board")
	}
	NormalizeBoard(b)
	p, err := s.pathFor(b.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	b.UpdatedAt = time.Now().UTC()
	if b.CreatedAt.IsZero() {
		b.CreatedAt = b.UpdatedAt
	}
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Load reads and normalizes the strat board with id.
func (s *BoardStore) Load(id string) (*StratBoard, error) {
	p, err := s.pathFor(id)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var b StratBoard
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	NormalizeBoard(&b)
	return &b, nil
}

// Delete removes the strat board file for id (no error if already absent).
func (s *BoardStore) Delete(id string) error {
	p, err := s.pathFor(id)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// List returns summaries for all saved strat boards, newest first.
func (s *BoardStore) List() ([]StratBoardSummary, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]StratBoardSummary, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		b, err := s.Load(id)
		if err != nil {
			continue
		}
		out = append(out, StratBoardSummary{
			ID:        b.ID,
			Title:     b.Title,
			MapKey:    b.MapKey,
			MapName:   b.MapName,
			Side:      b.Side,
			StepCount: len(b.Steps),
			UpdatedAt: b.UpdatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

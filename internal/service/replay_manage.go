package service

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/library"
)

// ReplayTitleResult is the response of PUT /api/replays/{id}/title and of the
// SetReplayTitle binding. An empty CustomTitle clears the override.
type ReplayTitleResult struct {
	ReplayID    string `json:"replayId"`
	CustomTitle string `json:"customTitle,omitempty"`
}

// DeleteReplayResult is the response of DELETE /api/replays/{id}. Deleted holds
// one human-readable artifact name per removed file/directory (never nil).
type DeleteReplayResult struct {
	ReplayID string   `json:"replayId"`
	Deleted  []string `json:"deleted"`
}

// ErrReplayNotFound is returned by DeleteReplay when no replay artifacts exist.
var ErrReplayNotFound = errors.New("replay not found")

// SetReplayTitle stores a user-assigned title for id, or clears it when title
// is empty/whitespace-only.
func (s *ReplayService) SetReplayTitle(id string, title string) (ReplayTitleResult, error) {
	if err := library.ValidateID(id); err != nil {
		return ReplayTitleResult{}, err
	}
	saved, err := s.titles.Set(id, title)
	if err != nil {
		return ReplayTitleResult{}, err
	}
	return ReplayTitleResult{ReplayID: id, CustomTitle: saved}, nil
}

// artifact is one on-disk piece of a replay that DeleteReplay may remove.
type artifact struct {
	path   string // absolute, containment-checked target
	dir    bool   // remove recursively
	label  string // human-readable name reported to the caller
	replay bool   // counts as "the replay exists" on its own
}

// deleteCandidates lists every artifact owned by replay id under the configured
// roots. Paths are resolved and containment-checked; anything that escapes its
// root is dropped instead of returned.
func (s *ReplayService) deleteCandidates(id string) []artifact {
	var out []artifact
	add := func(root, target, label string, dir, replay bool) {
		abs, ok := containedPath(root, target)
		if !ok {
			return
		}
		out = append(out, artifact{path: abs, dir: dir, label: label, replay: replay})
	}

	if dir := strings.TrimSpace(s.paths.DataDir); dir != "" {
		add(dir, filepath.Join(dir, "replays", id), "replays/"+id, true, true)
		add(dir, filepath.Join(dir, "imported", id+".json"), "imported/"+id+".json", false, true)
		add(dir, filepath.Join(dir, "sessions", id+".json"), "sessions/"+id+".json", false, false)
	}
	if dir := strings.TrimSpace(s.paths.VLRRReplaysDir); dir != "" {
		add(dir, filepath.Join(dir, id), "vlrr/"+id, true, true)
	}
	if dir := strings.TrimSpace(s.paths.V2TLibraryDir); dir != "" {
		matches := filepath.Join(dir, "matches")
		add(dir, filepath.Join(matches, id+".json"), "v2t/matches/"+id+".json", false, true)
		add(dir, filepath.Join(matches, id+"_analytics.json"), "v2t/matches/"+id+"_analytics.json", false, false)
		add(dir, filepath.Join(matches, id+"_timing.json"), "v2t/matches/"+id+"_timing.json", false, false)
		add(dir, filepath.Join(dir, "slides", id), "v2t/slides/"+id, true, false)
	}
	return out
}

// containedPath resolves target and reports whether it stays strictly inside
// root (not root itself). It is the delete-time guard against traversal.
func containedPath(root, target string) (string, bool) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return absTarget, true
}

// DeleteReplay permanently removes a replay's artifacts from every configured
// source (v2t, vlrr, imported), its coaching session, and its title override.
// It fails with ErrReplayNotFound when no replay artifact exists; sessions and
// title overrides alone do not make a replay.
func (s *ReplayService) DeleteReplay(id string) (DeleteReplayResult, error) {
	result := DeleteReplayResult{ReplayID: id, Deleted: []string{}}
	if err := library.ValidateID(id); err != nil {
		return result, err
	}

	candidates := s.deleteCandidates(id)
	exists := false
	for _, a := range candidates {
		if !a.replay {
			continue
		}
		if _, err := os.Lstat(a.path); err == nil {
			exists = true
			break
		}
	}
	if !exists {
		return result, ErrReplayNotFound
	}

	for _, a := range candidates {
		info, err := os.Lstat(a.path)
		if err != nil {
			continue
		}
		if a.dir != info.IsDir() {
			continue
		}
		if info.IsDir() {
			if err := os.RemoveAll(a.path); err != nil {
				return result, err
			}
		} else if err := os.Remove(a.path); err != nil {
			return result, err
		}
		result.Deleted = append(result.Deleted, a.label)
	}

	removedTitle, err := s.titles.Delete(id)
	if err != nil {
		return result, err
	}
	if removedTitle {
		result.Deleted = append(result.Deleted, "replay_titles.json")
	}
	return result, nil
}

package library

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/sitne/vlreplay/internal/config"
)

var (
	// IDs may contain dots (vlrr derives "match.v1-abcdef01" from "match.v1.vrf"), but the
	// path-safety rules below keep them usable as a single file/directory name segment.
	safeIDRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	safeRelRe   = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,256}$`)
	errNotFound = errors.New("replay not found")
)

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

// ReplaySource identifies the origin format of a replay item.
type ReplaySource string

const (
	SourceV2T      ReplaySource = "v2t"
	SourceVLRR     ReplaySource = "vlrr"
	SourceImported ReplaySource = "imported"
)

// ReplaySummary describes one replay entry in the unified library picker.
type ReplaySummary struct {
	ID           string       `json:"id"`
	Source       ReplaySource `json:"source"`
	Title        string       `json:"title"`
	CustomTitle  string       `json:"customTitle,omitempty"`
	MapName      string       `json:"mapName"`
	MapURL       string       `json:"mapUrl,omitempty"`
	RoundCount   int          `json:"roundCount"`
	DurationMs   int64        `json:"durationMs"`
	ModifiedMs   int64        `json:"modifiedMs"`
	ScoreText    string       `json:"scoreText,omitempty"`
	PlayersLabel string       `json:"playersLabel,omitempty"`
	HasAnalytics bool         `json:"hasAnalytics"`
	HasTiming    bool         `json:"hasTiming"`
	HasSlides    bool         `json:"hasSlides"`
	Path         string       `json:"-"`
}

// LoadedReplay contains the full replay payload and optional companion data.
type LoadedReplay struct {
	ID            string          `json:"id"`
	Source        ReplaySource    `json:"source"`
	RawJSON       json.RawMessage `json:"rawJson"`
	AnalyticsJSON json.RawMessage `json:"analyticsJson,omitempty"`
	TimingJSON    json.RawMessage `json:"timingJson,omitempty"`
	SlidesJSON    json.RawMessage `json:"slidesJson,omitempty"`
	MovementBase  string          `json:"movementBase,omitempty"`
	SlidesBase    string          `json:"slidesBase,omitempty"`
}

// Store discovers and serves v2t, vlrr, and user-imported replays.
type Store struct {
	paths config.Paths
}

// NewStore creates a unified replay store using resolved Paths.
func NewStore(paths config.Paths) *Store {
	return &Store{paths: paths}
}

// ValidateID checks that a replay ID is a single, safe path segment.
// Dots are allowed (vlrr IDs like "match.v1-abcdef01"), but hidden/dot-only
// names, "..", trailing dots, whitespace/separators, and Windows reserved
// device names are rejected so the ID can never traverse or alias a path.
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

func sanitizeRelPath(rel string) (string, error) {
	cleaned := strings.TrimLeft(strings.ReplaceAll(rel, "\\", "/"), "/")
	if !safeRelRe.MatchString(cleaned) || strings.Contains(cleaned, "..") {
		return "", errors.New("invalid relative path")
	}
	return filepath.FromSlash(cleaned), nil
}

func containPath(baseDir, target string) (string, error) {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes base directory")
	}
	return absTarget, nil
}

// ListReplays discovers replays from v2t library, vlrr cache, and imported user files.
func (s *Store) ListReplays() ([]ReplaySummary, error) {
	seen := make(map[string]struct{})
	var out []ReplaySummary

	addUnique := func(item ReplaySummary) {
		if _, exists := seen[item.ID]; exists {
			return
		}
		seen[item.ID] = struct{}{}
		out = append(out, item)
	}

	if s.paths.V2TLibraryDir != "" {
		for _, item := range s.scanV2TMatches(filepath.Join(s.paths.V2TLibraryDir, "matches")) {
			addUnique(item)
		}
	}
	if s.paths.DataDir != "" {
		for _, item := range s.scanVLRRReplays(filepath.Join(s.paths.DataDir, "replays")) {
			addUnique(item)
		}
	}
	if s.paths.VLRRReplaysDir != "" {
		for _, item := range s.scanVLRRReplays(s.paths.VLRRReplaysDir) {
			addUnique(item)
		}
	}
	if s.paths.DataDir != "" {
		for _, item := range s.scanImported(filepath.Join(s.paths.DataDir, "imported")) {
			addUnique(item)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ModifiedMs != out[j].ModifiedMs {
			return out[i].ModifiedMs > out[j].ModifiedMs
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
}

func (s *Store) scanV2TMatches(matchesDir string) []ReplaySummary {
	entries, err := os.ReadDir(matchesDir)
	if err != nil {
		return nil
	}
	var out []ReplaySummary
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasSuffix(name, ".json") ||
			strings.HasSuffix(name, "_analytics.json") ||
			strings.HasSuffix(name, "_timing.json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if ValidateID(id) != nil {
			continue
		}
		fullPath := filepath.Join(matchesDir, name)
		info, err := ent.Info()
		if err != nil {
			continue
		}
		summary, ok := s.parseV2TSummary(id, SourceV2T, fullPath, info.ModTime())
		if !ok {
			continue
		}
		out = append(out, summary)
	}
	return out
}

func (s *Store) scanVLRRReplays(replaysDir string) []ReplaySummary {
	entries, err := os.ReadDir(replaysDir)
	if err != nil {
		return nil
	}
	var out []ReplaySummary
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		id := ent.Name()
		if ValidateID(id) != nil {
			continue
		}
		bundleDir := filepath.Join(replaysDir, id, "bundle")
		replayPath := filepath.Join(bundleDir, "replay.json")
		info, err := os.Stat(replayPath)
		if err != nil || info.IsDir() {
			continue
		}
		summary, ok := parseVLRRSummary(id, bundleDir, replayPath, info.ModTime())
		if !ok {
			continue
		}
		out = append(out, summary)
	}
	return out
}

func (s *Store) scanImported(importedDir string) []ReplaySummary {
	entries, err := os.ReadDir(importedDir)
	if err != nil {
		return nil
	}
	var out []ReplaySummary
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(ent.Name(), ".json")
		if ValidateID(id) != nil {
			continue
		}
		fullPath := filepath.Join(importedDir, ent.Name())
		info, err := ent.Info()
		if err != nil {
			continue
		}
		if summary, ok := s.parseV2TSummary(id, SourceImported, fullPath, info.ModTime()); ok {
			out = append(out, summary)
			continue
		}
		if summary, ok := parseVLRRSummary(id, filepath.Dir(fullPath), fullPath, info.ModTime()); ok {
			summary.Source = SourceImported
			out = append(out, summary)
		}
	}
	return out
}

type v2tHeader struct {
	ReplayData *struct {
		Map    string `json:"map"`
		Roster map[string]struct {
			Name string `json:"name"`
			Team string `json:"team"`
		} `json:"roster"`
		Rounds []struct {
			RoundNum   int    `json:"roundNum"`
			Winner     string `json:"winner"`
			DurationMs int64  `json:"durationMs"`
		} `json:"rounds"`
	} `json:"replayData"`
}

func titleCase(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "Unknown"
	}
	runes := []rune(strings.ToLower(raw))
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

// defaultTitle builds the fallback list title as "<map> · 01/02 15:04" in local
// time. Raw replay IDs are deliberately omitted: the UI already shows the source
// (v2t VOD / vlrr VRF) as a badge, so an ID-only default is pure noise.
func defaultTitle(mapName string, modTime time.Time) string {
	name := strings.TrimSpace(mapName)
	if name == "" || strings.EqualFold(name, "Unknown") {
		name = "リプレイ"
	}
	return name + " · " + modTime.Local().Format("01/02 15:04")
}

func (s *Store) parseV2TSummary(id string, src ReplaySource, path string, modTime time.Time) (ReplaySummary, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ReplaySummary{}, false
	}
	var doc v2tHeader
	if err := json.Unmarshal(raw, &doc); err != nil || doc.ReplayData == nil {
		return ReplaySummary{}, false
	}
	rd := doc.ReplayData
	var durMs int64
	winsA, winsB := 0, 0
	for _, r := range rd.Rounds {
		durMs += r.DurationMs
		switch r.Winner {
		case "A":
			winsA++
		case "B":
			winsB++
		}
	}
	var names []string
	for _, p := range rd.Roster {
		if p.Name != "" {
			names = append(names, p.Name)
		}
	}
	sort.Strings(names)
	playersLabel := ""
	if len(names) > 0 {
		limit := min(4, len(names))
		playersLabel = strings.Join(names[:limit], ", ")
	}

	dir := filepath.Dir(path)
	_, errAnalytics := os.Stat(filepath.Join(dir, id+"_analytics.json"))
	_, errTiming := os.Stat(filepath.Join(dir, id+"_timing.json"))
	hasSlides := false
	if src == SourceV2T && s.paths.V2TLibraryDir != "" {
		_, errSlides := os.Stat(filepath.Join(s.paths.V2TLibraryDir, "slides", id, "manifest.json"))
		hasSlides = errSlides == nil
	}

	mapDisplay := titleCase(rd.Map)
	scoreText := ""
	if len(rd.Rounds) > 0 {
		scoreText = formatScore(winsA, winsB)
	}

	return ReplaySummary{
		ID:           id,
		Source:       src,
		Title:        defaultTitle(mapDisplay, modTime),
		MapName:      mapDisplay,
		RoundCount:   len(rd.Rounds),
		DurationMs:   durMs,
		ModifiedMs:   modTime.UnixMilli(),
		ScoreText:    scoreText,
		PlayersLabel: playersLabel,
		HasAnalytics: errAnalytics == nil,
		HasTiming:    errTiming == nil,
		HasSlides:    hasSlides,
		Path:         path,
	}, true
}

func formatScore(a, b int) string {
	return itoa(a) + " - " + itoa(b)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

type vlrrSummaryJSON struct {
	Version    int    `json:"version"`
	MapURL     string `json:"mapUrl"`
	MapName    string `json:"mapName"`
	DurationMs int64  `json:"durationMs"`
}

type vlrrHeader struct {
	MapURL     string `json:"mapUrl"`
	DurationMs int64  `json:"durationMs"`
	Rounds     []struct {
		ScoreDefenderStart int `json:"scoreDefenderStart"`
		ScoreAttackerStart int `json:"scoreAttackerStart"`
	} `json:"rounds"`
	Players []struct {
		AgentName string `json:"agentName"`
	} `json:"players"`
}

// loadMapDisplayNames reads maps.json from synced/local or vlrr asset dirs so
// new VALORANT maps (and HURM maps) resolve to their official displayName
// without code edits.
func loadMapDisplayNames(dirs ...string) map[string]string {
	out := map[string]string{}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, "maps.json"))
		if err != nil {
			continue
		}
		var env struct {
			Data []struct {
				DisplayName string `json:"displayName"`
				MapURL      string `json:"mapUrl"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		for _, m := range env.Data {
			if m.MapURL == "" || m.DisplayName == "" {
				continue
			}
			out[strings.ToLower(strings.TrimRight(m.MapURL, "/"))] = m.DisplayName
			parts := strings.Split(strings.TrimRight(m.MapURL, "/"), "/")
			if len(parts) > 0 && parts[len(parts)-1] != "" {
				out[strings.ToLower(parts[len(parts)-1])] = m.DisplayName
			}
		}
	}
	return out
}

func mapNameFromURLWithCatalog(mapURL string, catalog map[string]string) string {
	norm := strings.ToLower(strings.TrimRight(strings.TrimSpace(mapURL), "/"))
	if name, ok := catalog[norm]; ok && name != "" {
		return name
	}
	parts := strings.Split(norm, "/")
	if len(parts) > 0 {
		if name, ok := catalog[parts[len(parts)-1]]; ok && name != "" {
			return name
		}
	}
	return mapNameFromURL(mapURL)
}

func mapNameFromURL(mapURL string) string {
	parts := strings.Split(strings.TrimRight(mapURL, "/"), "/")
	if len(parts) == 0 {
		return "Unknown"
	}
	slug := parts[len(parts)-1]
	known := map[string]string{
		"Ascent":   "Ascent",
		"Duality":  "Bind",
		"Bonsai":   "Split",
		"Triad":    "Haven",
		"Port":     "Icebox",
		"Foxtrot":  "Breeze",
		"Canyon":   "Fracture",
		"Pitt":     "Pearl",
		"Jam":      "Lotus",
		"Juliett":  "Sunset",
		"Infinity": "Abyss",
		"Rook":     "Corrode",
		"Plummet":  "Summit",
		"Vesta":    "Vesta",
	}
	if mapped, ok := known[slug]; ok {
		return mapped
	}
	return titleCase(slug)
}

func parseVLRRSummary(id, bundleDir, replayPath string, modTime time.Time) (ReplaySummary, bool) {
	// Fast path via summary.json + lightweight round count check, fallback to replay.json header.
	var mapURL, mapName string
	var durMs int64

	if sumBytes, err := os.ReadFile(filepath.Join(bundleDir, "summary.json")); err == nil {
		var sj vlrrSummaryJSON
		if json.Unmarshal(sumBytes, &sj) == nil {
			mapURL = sj.MapURL
			mapName = sj.MapName
			durMs = sj.DurationMs
		}
	}

	raw, err := os.ReadFile(replayPath)
	if err != nil {
		return ReplaySummary{}, false
	}
	var hdr vlrrHeader
	if err := json.Unmarshal(raw, &hdr); err != nil || len(hdr.Rounds) == 0 {
		return ReplaySummary{}, false
	}
	if mapURL == "" {
		mapURL = hdr.MapURL
	}
	if mapName == "" {
		mapName = mapNameFromURL(mapURL)
	}
	if durMs == 0 {
		durMs = hdr.DurationMs
	}

	last := hdr.Rounds[len(hdr.Rounds)-1]
	scoreText := formatScore(last.ScoreDefenderStart, last.ScoreAttackerStart)

	var agents []string
	for i := 0; i < len(hdr.Players) && i < 5; i++ {
		if hdr.Players[i].AgentName != "" {
			agents = append(agents, hdr.Players[i].AgentName)
		}
	}

	return ReplaySummary{
		ID:           id,
		Source:       SourceVLRR,
		Title:        defaultTitle(mapName, modTime),
		MapName:      mapName,
		MapURL:       mapURL,
		RoundCount:   len(hdr.Rounds),
		DurationMs:   durMs,
		ModifiedMs:   modTime.UnixMilli(),
		ScoreText:    scoreText,
		PlayersLabel: strings.Join(agents, ", "),
		Path:         replayPath,
	}, true
}

// LoadReplay returns the full JSON payload and optional companion files for replay id.
func (s *Store) LoadReplay(id string) (*LoadedReplay, error) {
	if err := ValidateID(id); err != nil {
		return nil, err
	}

	if s.paths.V2TLibraryDir != "" {
		matchesDir := filepath.Join(s.paths.V2TLibraryDir, "matches")
		mainPath := filepath.Join(matchesDir, id+".json")
		if raw, err := os.ReadFile(mainPath); err == nil {
			loaded := &LoadedReplay{
				ID:      id,
				Source:  SourceV2T,
				RawJSON: json.RawMessage(raw),
			}
			if aBytes, err := os.ReadFile(filepath.Join(matchesDir, id+"_analytics.json")); err == nil {
				loaded.AnalyticsJSON = json.RawMessage(aBytes)
			}
			if tBytes, err := os.ReadFile(filepath.Join(matchesDir, id+"_timing.json")); err == nil {
				loaded.TimingJSON = json.RawMessage(tBytes)
			}
			slidesDir := filepath.Join(s.paths.V2TLibraryDir, "slides", id)
			if sBytes, err := os.ReadFile(filepath.Join(slidesDir, "manifest.json")); err == nil {
				loaded.SlidesJSON = json.RawMessage(sBytes)
				loaded.SlidesBase = "/replays/" + id + "/slides/"
			}
			return loaded, nil
		}
	}

	if s.paths.DataDir != "" {
		replayPath := filepath.Join(s.paths.DataDir, "replays", id, "bundle", "replay.json")
		if raw, err := os.ReadFile(replayPath); err == nil {
			return &LoadedReplay{
				ID:           id,
				Source:       SourceVLRR,
				RawJSON:      json.RawMessage(raw),
				MovementBase: "/replays/" + id + "/",
			}, nil
		}
	}

	if s.paths.VLRRReplaysDir != "" {
		replayPath := filepath.Join(s.paths.VLRRReplaysDir, id, "bundle", "replay.json")
		if raw, err := os.ReadFile(replayPath); err == nil {
			return &LoadedReplay{
				ID:           id,
				Source:       SourceVLRR,
				RawJSON:      json.RawMessage(raw),
				MovementBase: "/replays/" + id + "/",
			}, nil
		}
	}

	if s.paths.DataDir != "" {
		impPath := filepath.Join(s.paths.DataDir, "imported", id+".json")
		if raw, err := os.ReadFile(impPath); err == nil {
			return &LoadedReplay{
				ID:      id,
				Source:  SourceImported,
				RawJSON: json.RawMessage(raw),
			}, nil
		}
	}

	return nil, errNotFound
}

// ResolveReplayAsset resolves binary movement files (.bin) or slide images (.webp) safely.
func (s *Store) ResolveReplayAsset(id, rel string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}
	cleanRel, err := sanitizeRelPath(rel)
	if err != nil {
		return "", err
	}
	slash := filepath.ToSlash(cleanRel)
	if strings.HasPrefix(slash, "slides/") && s.paths.V2TLibraryDir != "" {
		slidesDir := filepath.Join(s.paths.V2TLibraryDir, "slides", id)
		sub := strings.TrimPrefix(slash, "slides/")
		target, err := containPath(slidesDir, filepath.Join(slidesDir, filepath.FromSlash(sub)))
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			return target, nil
		}
	}

	if s.paths.DataDir != "" {
		bundleDir := filepath.Join(s.paths.DataDir, "replays", id, "bundle")
		if target, err := containPath(bundleDir, filepath.Join(bundleDir, cleanRel)); err == nil {
			if info, err := os.Stat(target); err == nil && !info.IsDir() {
				return target, nil
			}
		}
	}

	if s.paths.VLRRReplaysDir != "" {
		bundleDir := filepath.Join(s.paths.VLRRReplaysDir, id, "bundle")
		target, err := containPath(bundleDir, filepath.Join(bundleDir, cleanRel))
		if err != nil {
			return "", err
		}
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			return target, nil
		}
	}
	return "", os.ErrNotExist
}

// ImportReplayBytes validates and atomically stores an imported v2t/vlrr JSON replay.
func (s *Store) ImportReplayBytes(filename string, raw []byte) (ReplaySummary, error) {
	if len(raw) == 0 {
		return ReplaySummary{}, errors.New("empty replay payload")
	}

	var probe struct {
		ReplayData json.RawMessage `json:"replayData"`
		Rounds     json.RawMessage `json:"rounds"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return ReplaySummary{}, errors.New("invalid JSON file")
	}
	if len(probe.ReplayData) == 0 && len(probe.Rounds) == 0 {
		return ReplaySummary{}, errors.New("JSON is neither a v2t ReplayDocument nor a vlrr ReplayBundle")
	}

	sum := sha256.Sum256(raw)
	base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	slug := strings.Trim(b.String(), "_-")
	if len(slug) > 32 {
		slug = slug[:32]
	}
	if slug == "" {
		slug = "replay"
	}
	id := "imp_" + slug + "_" + hex.EncodeToString(sum[:4])

	impDir := filepath.Join(s.paths.DataDir, "imported")
	if err := os.MkdirAll(impDir, 0o755); err != nil {
		return ReplaySummary{}, err
	}
	target := filepath.Join(impDir, id+".json")
	tmp, err := os.CreateTemp(impDir, id+".*.tmp")
	if err != nil {
		return ReplaySummary{}, err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return ReplaySummary{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return ReplaySummary{}, err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return ReplaySummary{}, err
	}

	now := time.Now()
	if s2, ok := s.parseV2TSummary(id, SourceImported, target, now); ok {
		return s2, nil
	}
	if s2, ok := parseVLRRSummary(id, impDir, target, now); ok {
		s2.Source = SourceImported
		return s2, nil
	}
	// Neither parser accepts the payload: drop the file this call just renamed
	// into place so a rejected import does not leave orphaned data behind.
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return ReplaySummary{}, err
	}
	return ReplaySummary{}, errors.New("unsupported replay structure")
}

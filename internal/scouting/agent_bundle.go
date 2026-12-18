package scouting

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/replay"
)

// AgentBundleSchemaVersion is the versioned contract for agent-agnostic
// scouting export bundles consumed by external slide/report builders.
const AgentBundleSchemaVersion = "vlreplay.agent-bundle/v1"

// Agent bundle size bounds. They mirror export.go so an MCP-triggered bundle
// export cannot exhaust disk space.
const (
	MaxAgentBundleBoardPNGBytes = 16 << 20
	MaxAgentBundleTotalPNGBytes = 128 << 20
)

// RoundKillFact is one verified kill event within a round, using replay world
// coordinates so downstream agents never guess positions.
type RoundKillFact struct {
	TMs         int64     `json:"tMs"`
	DelaySec    float64   `json:"delaySec"`
	KillerSlot  *int      `json:"killerSlot,omitempty"`
	KillerAgent string    `json:"killerAgent,omitempty"`
	KillerTeam  string    `json:"killerTeam,omitempty"`
	VictimSlot  int       `json:"victimSlot"`
	VictimAgent string    `json:"victimAgent,omitempty"`
	VictimTeam  string    `json:"victimTeam,omitempty"`
	Weapon      string    `json:"weapon,omitempty"`
	Headshot    bool      `json:"headshot,omitempty"`
	Wallbang    bool      `json:"wallbang,omitempty"`
	KillerPos   []float64 `json:"killerPos,omitempty"`
	VictimPos   []float64 `json:"victimPos,omitempty"`
}

// RoundAbilityFact is one verified or VOD-inferred ability placement in a round.
type RoundAbilityFact struct {
	Name        string  `json:"name"`
	Category    string  `json:"category,omitempty"`
	Agent       string  `json:"agent,omitempty"`
	Team        string  `json:"team,omitempty"`
	SpawnMs     int64   `json:"spawnMs"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Confidence  float64 `json:"confidence"`
	NeedsReview bool    `json:"needsReview"`
}

// RoundBundleAssets lists relative paths (confined inside the bundle root) to
// visual assets rendered or captured for one round.
type RoundBundleAssets struct {
	BoardPNGs      []string `json:"boardPngs"`
	MinimapRawPNG  string   `json:"minimapRawPng,omitempty"`
	MinimapClipGIF string   `json:"minimapClipGif,omitempty"`
	HUDStripPNG    string   `json:"hudStripPng,omitempty"`
}

// RoundFacts is the structured, deterministic per-round fact sheet written to
// rNN/round_facts.json and embedded in manifest.json.
type RoundFacts struct {
	ReplayID           string             `json:"replayId"`
	MapName            string             `json:"mapName"`
	RoundNumber        int                `json:"roundNumber"`
	AttackerTeam       string             `json:"attackerTeam"`
	DefenderTeam       string             `json:"defenderTeam"`
	AttackComp         []string           `json:"attackComp"`
	DefenseComp        []string           `json:"defenseComp"`
	FormationL2R       string             `json:"formationL2R,omitempty"`
	SpikePlanted       bool               `json:"spikePlanted"`
	SpikePlantMs       int64              `json:"spikePlantMs,omitempty"`
	SpikeSite          string             `json:"spikeSite,omitempty"`
	Kills              []RoundKillFact    `json:"kills"`
	Abilities          []RoundAbilityFact `json:"abilities"`
	ValidationWarnings []string           `json:"validationWarnings,omitempty"`
	VODTimestampURL    string             `json:"vodTimestampUrl,omitempty"`
	Assets             RoundBundleAssets  `json:"assets"`
}

// AgentBundleManifest is the top-level manifest.json contract for an
// agent-agnostic scouting export bundle.
type AgentBundleManifest struct {
	SchemaVersion string       `json:"schemaVersion"`
	GeneratedAt   string       `json:"generatedAt"`
	ReplayID      string       `json:"replayId"`
	MapName       string       `json:"mapName"`
	Rounds        []RoundFacts `json:"rounds"`
}

// WriteAgentBundle writes manifest.json, per-round rNN/round_facts.json, and
// rNN/<board_file>.png strictly confined inside outDir. It returns the
// canonical path to manifest.json.
//
// All boardPNGs keys and RoundBundleAssets references are validated before any
// file is written: absolute paths, drive letters, ".." traversal, nested
// subdirectories, non-PNG board keys, and symlink escapes are rejected.
func WriteAgentBundle(outDir string, manifest *AgentBundleManifest, boardPNGs map[string][]byte) (string, error) {
	if strings.TrimSpace(outDir) == "" {
		return "", fmt.Errorf("agent bundle: outDir is required")
	}
	if strings.ContainsRune(outDir, 0) {
		return "", fmt.Errorf("agent bundle: outDir contains NUL byte")
	}
	if manifest == nil {
		return "", fmt.Errorf("agent bundle: manifest is required")
	}

	// Copy top-level manifest so defaults and slice normalization do not mutate
	// the caller's struct unexpectedly.
	outManifest := *manifest
	outManifest.SchemaVersion = strings.TrimSpace(outManifest.SchemaVersion)
	if outManifest.SchemaVersion == "" {
		outManifest.SchemaVersion = AgentBundleSchemaVersion
	} else if outManifest.SchemaVersion != AgentBundleSchemaVersion {
		return "", fmt.Errorf("agent bundle: unsupported schemaVersion %q (want %q)", outManifest.SchemaVersion, AgentBundleSchemaVersion)
	}
	if strings.TrimSpace(outManifest.GeneratedAt) == "" {
		outManifest.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	}

	outManifest.Rounds = make([]RoundFacts, len(manifest.Rounds))
	seenRounds := make(map[int]bool, len(manifest.Rounds))
	roundIndexByDir := make(map[string]int, len(manifest.Rounds))
	for i, r := range manifest.Rounds {
		if r.RoundNumber < 1 {
			return "", fmt.Errorf("agent bundle: rounds[%d].roundNumber must be >= 1, got %d", i, r.RoundNumber)
		}
		if seenRounds[r.RoundNumber] {
			return "", fmt.Errorf("agent bundle: duplicate roundNumber %d", r.RoundNumber)
		}
		seenRounds[r.RoundNumber] = true

		cp := cloneRoundFacts(r)
		if cp.ReplayID == "" {
			cp.ReplayID = outManifest.ReplayID
		}
		if cp.MapName == "" {
			cp.MapName = outManifest.MapName
		}
		if err := validateRoundAssets(cp.Assets); err != nil {
			return "", fmt.Errorf("agent bundle: round %d assets: %w", cp.RoundNumber, err)
		}
		outManifest.Rounds[i] = cp
		roundIndexByDir[roundDirName(cp.RoundNumber)] = i
	}

	// Validate all boardPNGs keys and sizes up front so a bad key fails cleanly
	// without writing partial output.
	type validatedPNG struct {
		roundDir string
		fileName string
		relSlash string
		data     []byte
	}
	pngKeys := make([]string, 0, len(boardPNGs))
	for k := range boardPNGs {
		pngKeys = append(pngKeys, k)
	}
	sort.Strings(pngKeys)

	validatedPNGs := make([]validatedPNG, 0, len(pngKeys))
	var totalPNGBytes int64
	for _, key := range pngKeys {
		rDir, fName, err := validateBoardPNGKey(key)
		if err != nil {
			return "", fmt.Errorf("agent bundle: boardPNGs[%q]: %w", key, err)
		}
		raw := boardPNGs[key]
		if int64(len(raw)) > MaxAgentBundleBoardPNGBytes {
			return "", fmt.Errorf("agent bundle: boardPNGs[%q] is %d bytes (maximum %d)", key, len(raw), MaxAgentBundleBoardPNGBytes)
		}
		totalPNGBytes += int64(len(raw))
		if totalPNGBytes > MaxAgentBundleTotalPNGBytes {
			return "", fmt.Errorf("agent bundle: board PNGs total more than %d bytes", MaxAgentBundleTotalPNGBytes)
		}
		relSlash := rDir + "/" + fName
		validatedPNGs = append(validatedPNGs, validatedPNG{
			roundDir: rDir,
			fileName: fName,
			relSlash: relSlash,
			data:     raw,
		})
		if idx, ok := roundIndexByDir[rDir]; ok {
			outManifest.Rounds[idx].Assets.BoardPNGs = appendUniqueString(outManifest.Rounds[idx].Assets.BoardPNGs, relSlash)
		}
	}

	rootEval, err := ensureRoot(outDir)
	if err != nil {
		return "", fmt.Errorf("agent bundle: %w", err)
	}

	// Write per-round round_facts.json files.
	for i := range outManifest.Rounds {
		r := &outManifest.Rounds[i]
		rDirPath, err := ensureConfinedSubdir(rootEval, roundDirName(r.RoundNumber))
		if err != nil {
			return "", fmt.Errorf("agent bundle: round %d dir: %w", r.RoundNumber, err)
		}
		factsRaw, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return "", fmt.Errorf("agent bundle: encode round %d facts: %w", r.RoundNumber, err)
		}
		factsRaw = append(factsRaw, '\n')
		factsPath := filepath.Join(rDirPath, "round_facts.json")
		if err := writeConfinedFile(rootEval, factsPath, factsRaw); err != nil {
			return "", fmt.Errorf("agent bundle: write round %d facts: %w", r.RoundNumber, err)
		}
	}

	// Write per-round board PNGs.
	for _, p := range validatedPNGs {
		rDirPath, err := ensureConfinedSubdir(rootEval, p.roundDir)
		if err != nil {
			return "", fmt.Errorf("agent bundle: dir for %q: %w", p.relSlash, err)
		}
		pngPath := filepath.Join(rDirPath, p.fileName)
		if err := writeConfinedFile(rootEval, pngPath, p.data); err != nil {
			return "", fmt.Errorf("agent bundle: write %q: %w", p.relSlash, err)
		}
	}

	// Write top-level manifest.json last so its presence signals a complete write.
	manifestRaw, err := json.MarshalIndent(&outManifest, "", "  ")
	if err != nil {
		return "", fmt.Errorf("agent bundle: encode manifest: %w", err)
	}
	manifestRaw = append(manifestRaw, '\n')
	manifestPath := filepath.Join(rootEval, "manifest.json")
	if err := writeConfinedFile(rootEval, manifestPath, manifestRaw); err != nil {
		return "", fmt.Errorf("agent bundle: write manifest: %w", err)
	}
	return manifestPath, nil
}

// BuildAgentBundleManifest constructs an AgentBundleManifest and schematic
// per-round board PNGs from a loaded replay.Bundle. When rounds is empty, all
// rounds in the replay are included.
func BuildAgentBundleManifest(b *replay.Bundle, rounds []int, vodBaseURL string) (*AgentBundleManifest, map[string][]byte, error) {
	if b == nil {
		return nil, nil, fmt.Errorf("no replay bundle loaded")
	}
	if len(b.Rounds) == 0 {
		return nil, nil, fmt.Errorf("replay %q has no rounds", b.ReplayID)
	}

	selected, err := normalizeBundleRounds(rounds, len(b.Rounds))
	if err != nil {
		return nil, nil, err
	}

	baseVOD := strings.TrimSpace(vodBaseURL)
	if baseVOD == "" {
		baseVOD = strings.TrimSpace(b.SourceVODURL)
	}
	if baseVOD != "" {
		if err := validateVODBaseURL(baseVOD); err != nil {
			return nil, nil, err
		}
	}

	playersBySlot := make(map[int]*replay.Player, len(b.Players))
	for i := range b.Players {
		playersBySlot[b.Players[i].Slot] = &b.Players[i]
	}

	mapName := mapCode(b.MapURL)
	manifest := &AgentBundleManifest{
		SchemaVersion: AgentBundleSchemaVersion,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		ReplayID:      b.ReplayID,
		MapName:       mapName,
		Rounds:        make([]RoundFacts, 0, len(selected)),
	}
	boardPNGs := make(map[string][]byte, len(selected))

	for _, rNum := range selected {
		rIdx := rNum - 1
		r := &b.Rounds[rIdx]

		atkTeam := r.AttackerStartTeam
		defTeam := oppositeStartTeam(atkTeam)

		atkComp := make([]string, 0, 5)
		defComp := make([]string, 0, 5)
		for i := range b.Players {
			p := &b.Players[i]
			if p.StartTeam == atkTeam {
				atkComp = append(atkComp, p.AgentName)
			} else {
				defComp = append(defComp, p.AgentName)
			}
		}
		sort.Strings(atkComp)
		sort.Strings(defComp)

		var warnings []string
		if mapName == "" {
			warnings = append(warnings, "mapName is empty; replay mapUrl was not set")
		}
		if len(atkComp) != 5 || len(defComp) != 5 {
			warnings = append(warnings, fmt.Sprintf("incomplete roster composition (attack=%d, defense=%d)", len(atkComp), len(defComp)))
		}

		kills := make([]RoundKillFact, 0)
		for i := range b.Kills {
			k := &b.Kills[i]
			if k.Round != rIdx {
				continue
			}
			kf := RoundKillFact{
				TMs:        k.T,
				DelaySec:   math.Round(float64(k.T-r.BuyEndMs)/100.0) / 10.0,
				KillerSlot: k.KillerSlot,
				VictimSlot: k.VictimSlot,
				Weapon:     k.Weapon,
				Headshot:   k.Headshot,
				Wallbang:   k.Wallbang,
			}
			if k.KillerSlot != nil {
				if p := playersBySlot[*k.KillerSlot]; p != nil {
					kf.KillerAgent = p.AgentName
					kf.KillerTeam = sideForTeam(p.StartTeam, r)
				}
			}
			if p := playersBySlot[k.VictimSlot]; p != nil {
				kf.VictimAgent = p.AgentName
				kf.VictimTeam = sideForTeam(p.StartTeam, r)
			}
			if len(k.KillerPos) >= 2 {
				kf.KillerPos = []float64{k.KillerPos[0], k.KillerPos[1]}
			}
			if len(k.VictimPos) >= 2 {
				kf.VictimPos = []float64{k.VictimPos[0], k.VictimPos[1]}
			}
			kills = append(kills, kf)
		}
		sort.SliceStable(kills, func(i, j int) bool { return kills[i].TMs < kills[j].TMs })

		abilities := make([]RoundAbilityFact, 0)
		missingAbilityCoords := 0
		for i := range b.Abilities {
			ab := &b.Abilities[i]
			if ab.Round != rIdx && replay.FindRoundIndexAtTime(b.Rounds, float64(ab.SpawnMs)) != rIdx {
				continue
			}
			af := RoundAbilityFact{
				Name:       ab.Name,
				Category:   ab.Category,
				SpawnMs:    ab.SpawnMs,
				Confidence: 1.0,
			}
			if ab.Team != nil {
				af.Team = *ab.Team
			}
			if ab.Slot != nil {
				if p := playersBySlot[*ab.Slot]; p != nil {
					af.Agent = p.AgentName
					if af.Team == "" {
						af.Team = sideForTeam(p.StartTeam, r)
					}
				}
			}
			if len(ab.SpawnPos) >= 2 {
				af.X = ab.SpawnPos[0]
				af.Y = ab.SpawnPos[1]
			} else {
				missingAbilityCoords++
				af.NeedsReview = true
			}
			if ab.Meta != nil {
				if conf, ok := ab.Meta["confidence"].(float64); ok {
					af.Confidence = conf
					if conf < 0.7 {
						af.NeedsReview = true
					}
				}
				if nr, ok := ab.Meta["needsReview"].(bool); ok && nr {
					af.NeedsReview = true
				}
			}
			abilities = append(abilities, af)
		}
		sort.SliceStable(abilities, func(i, j int) bool { return abilities[i].SpawnMs < abilities[j].SpawnMs })
		if missingAbilityCoords > 0 {
			warnings = append(warnings, fmt.Sprintf("%d ability events missing spawn coordinates", missingAbilityCoords))
		}

		assets := RoundBundleAssets{
			BoardPNGs: []string{},
		}
		if diag, derr := RenderRoundDiagram(b, rNum, 0); derr == nil && len(diag.PNG) > 0 {
			relPath := fmt.Sprintf("%s/board_t00.png", roundDirName(rNum))
			boardPNGs[relPath] = diag.PNG
			assets.BoardPNGs = append(assets.BoardPNGs, relPath)
		} else {
			warnings = append(warnings, "no pose data available at buy end for schematic board render")
		}

		rf := RoundFacts{
			ReplayID:           b.ReplayID,
			MapName:            mapName,
			RoundNumber:        rNum,
			AttackerTeam:       atkTeam,
			DefenderTeam:       defTeam,
			AttackComp:         atkComp,
			DefenseComp:        defComp,
			SpikePlanted:       r.PlantMs != nil,
			Kills:              kills,
			Abilities:          abilities,
			ValidationWarnings: warnings,
			Assets:             assets,
		}
		if r.PlantMs != nil {
			rf.SpikePlantMs = *r.PlantMs
		}
		if r.PlantSite != nil {
			rf.SpikeSite = *r.PlantSite
		}
		if baseVOD != "" {
			sec := int(math.Max(0, math.Round(b.SourceVODStartSec+float64(r.ResetMs)/1000.0)))
			rf.VODTimestampURL = appendVODTimestamp(baseVOD, sec)
		}
		manifest.Rounds = append(manifest.Rounds, rf)
	}

	return manifest, boardPNGs, nil
}

func roundDirName(roundNumber int) string {
	return fmt.Sprintf("r%02d", roundNumber)
}

func cloneRoundFacts(r RoundFacts) RoundFacts {
	cp := r
	if r.AttackComp != nil {
		cp.AttackComp = append([]string(nil), r.AttackComp...)
	} else {
		cp.AttackComp = []string{}
	}
	if r.DefenseComp != nil {
		cp.DefenseComp = append([]string(nil), r.DefenseComp...)
	} else {
		cp.DefenseComp = []string{}
	}
	if r.Kills != nil {
		cp.Kills = append([]RoundKillFact(nil), r.Kills...)
	} else {
		cp.Kills = []RoundKillFact{}
	}
	if r.Abilities != nil {
		cp.Abilities = append([]RoundAbilityFact(nil), r.Abilities...)
	} else {
		cp.Abilities = []RoundAbilityFact{}
	}
	if r.ValidationWarnings != nil {
		cp.ValidationWarnings = append([]string(nil), r.ValidationWarnings...)
	}
	if r.Assets.BoardPNGs != nil {
		cp.Assets.BoardPNGs = append([]string(nil), r.Assets.BoardPNGs...)
	} else {
		cp.Assets.BoardPNGs = []string{}
	}
	return cp
}

func appendUniqueString(dst []string, item string) []string {
	for _, existing := range dst {
		if existing == item {
			return dst
		}
	}
	return append(dst, item)
}

// validateBoardPNGKey enforces that every board PNG key is a safe 2-segment
// relative path of the form "rNN/<file>.png" with no path traversal.
func validateBoardPNGKey(key string) (roundDir, fileName string, err error) {
	if strings.TrimSpace(key) == "" {
		return "", "", fmt.Errorf("empty board PNG key")
	}
	if strings.ContainsRune(key, 0) {
		return "", "", fmt.Errorf("key contains NUL byte")
	}
	if filepath.IsAbs(key) || filepath.VolumeName(key) != "" || strings.HasPrefix(key, "/") || strings.HasPrefix(key, `\`) {
		return "", "", fmt.Errorf("absolute path is not allowed")
	}
	norm := strings.ReplaceAll(key, `\`, "/")
	parts := strings.Split(norm, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("must be rNN/<file>.png")
	}
	roundDir, fileName = parts[0], parts[1]
	if !isSafeRoundDir(roundDir) {
		return "", "", fmt.Errorf("invalid round directory %q (expected rNN)", roundDir)
	}
	if !isSafeAssetFileName(fileName, ".png") {
		return "", "", fmt.Errorf("invalid PNG filename %q", fileName)
	}
	return roundDir, fileName, nil
}

func validateRoundAssets(assets RoundBundleAssets) error {
	for _, p := range assets.BoardPNGs {
		if _, _, err := validateBoardPNGKey(p); err != nil {
			return fmt.Errorf("boardPngs entry %q: %w", p, err)
		}
	}
	if assets.MinimapRawPNG != "" {
		if err := validateRelativeAssetPath(assets.MinimapRawPNG, ".png"); err != nil {
			return fmt.Errorf("minimapRawPng %q: %w", assets.MinimapRawPNG, err)
		}
	}
	if assets.MinimapClipGIF != "" {
		if err := validateRelativeAssetPath(assets.MinimapClipGIF, ".gif"); err != nil {
			return fmt.Errorf("minimapClipGif %q: %w", assets.MinimapClipGIF, err)
		}
	}
	if assets.HUDStripPNG != "" {
		if err := validateRelativeAssetPath(assets.HUDStripPNG, ".png"); err != nil {
			return fmt.Errorf("hudStripPng %q: %w", assets.HUDStripPNG, err)
		}
	}
	return nil
}

func validateRelativeAssetPath(ref, wantExt string) error {
	if strings.ContainsRune(ref, 0) {
		return fmt.Errorf("contains NUL byte")
	}
	if filepath.IsAbs(ref) || filepath.VolumeName(ref) != "" || strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, `\`) {
		return fmt.Errorf("absolute path is not allowed")
	}
	norm := strings.ReplaceAll(ref, `\`, "/")
	parts := strings.Split(norm, "/")
	if len(parts) != 2 {
		return fmt.Errorf("must be rNN/<file>%s", wantExt)
	}
	if !isSafeRoundDir(parts[0]) {
		return fmt.Errorf("invalid round directory %q", parts[0])
	}
	if !isSafeAssetFileName(parts[1], wantExt) {
		return fmt.Errorf("invalid asset filename %q", parts[1])
	}
	return nil
}

func isSafeRoundDir(seg string) bool {
	if len(seg) < 3 || seg[0] != 'r' {
		return false
	}
	for i := 1; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(seg[1:])
	return err == nil && n >= 1
}

func isSafeAssetFileName(name, wantExt string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") || len(name) > 128 {
		return false
	}
	if !strings.EqualFold(filepath.Ext(name), wantExt) {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func ensureConfinedSubdir(rootEval, sub string) (string, error) {
	dir := filepath.Join(rootEval, sub)
	if err := containWithin(rootEval, dir); err != nil {
		return "", err
	}
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to traverse symlink directory %q", sub)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%q exists and is not a directory", sub)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	eval, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if err := containWithin(rootEval, eval); err != nil {
		return "", err
	}
	return eval, nil
}

func writeConfinedFile(rootEval, target string, data []byte) error {
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if err := containWithin(rootEval, abs); err != nil {
		return err
	}
	parentEval, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return err
	}
	if err := containWithin(rootEval, parentEval); err != nil {
		return err
	}
	if info, err := os.Lstat(abs); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to overwrite symlink %q", filepath.Base(abs))
		}
		if info.IsDir() {
			return fmt.Errorf("refusing to overwrite directory %q", filepath.Base(abs))
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(abs, data, 0o644)
}

func normalizeBundleRounds(rounds []int, total int) ([]int, error) {
	if len(rounds) == 0 {
		out := make([]int, total)
		for i := range out {
			out[i] = i + 1
		}
		return out, nil
	}
	seen := make(map[int]bool, len(rounds))
	out := make([]int, 0, len(rounds))
	for _, r := range rounds {
		if r < 1 || r > total {
			return nil, fmt.Errorf("round %d out of range (1..%d)", r, total)
		}
		if seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	sort.Ints(out)
	return out, nil
}

func oppositeStartTeam(startTeam string) string {
	switch strings.ToLower(strings.TrimSpace(startTeam)) {
	case "attacker":
		return "defender"
	case "defender":
		return "attacker"
	default:
		return ""
	}
}

func validateVODBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid vodBaseUrl: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("vodBaseUrl must be an http or https URL")
	}
	return nil
}

func appendVODTimestamp(base string, sec int) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	q.Set("t", strconv.Itoa(sec))
	u.RawQuery = q.Encode()
	return u.String()
}

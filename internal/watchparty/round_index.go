package watchparty

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/scouting"
)

// IndexedRound stores one 2D replay round's multimodal embedding (diagrams + structured facts)
// and Decision 1 tactical tags for both natural-language search and Replay-to-Replay similarity.
type IndexedRound struct {
	ReplayID     string    `json:"replay_id"`
	MatchLabel   string    `json:"match_label,omitempty"`
	MapCode      string    `json:"map_code,omitempty"`
	RoundNumber  int       `json:"round_number"`
	WinningSide  string    `json:"winning_side,omitempty"`
	PlantSite    string    `json:"plant_site,omitempty"`
	Kills        int       `json:"kills"`
	DurationSec  float64   `json:"duration_sec"`
	AttackStyle  string    `json:"attack_style,omitempty"`
	DefenseStyle string    `json:"defense_style,omitempty"`
	IsNotable    float64   `json:"is_notable,omitempty"`
	SummaryText  string    `json:"summary_text"`
	Embedding    []float32 `json:"embedding"`
}

// RoundIndex is a portable, per-replay 2D tactical search index saved under %APPDATA%\vlreplay\watchparty\.
type RoundIndex struct {
	Version      int            `json:"version"`
	ReplayID     string         `json:"replay_id"`
	MatchLabel   string         `json:"match_label,omitempty"`
	MapCode      string         `json:"map_code,omitempty"`
	IndexedAtUTC time.Time      `json:"indexed_at_utc"`
	EmbedModel   string         `json:"embed_model"`
	EmbedDim     int            `json:"embed_dim"`
	Rounds       []IndexedRound `json:"rounds"`
}

// RoundSearchFilter narrows natural-language or Replay-to-Replay round search.
type RoundSearchFilter struct {
	MapCode         string
	AttackStyle     string
	DefenseStyle    string
	PlantSite       string
	ExcludeReplayID string
	TopK            int
}

// RoundSearchHit is one matched 2D replay round.
type RoundSearchHit struct {
	Round      IndexedRound `json:"round"`
	Similarity float64      `json:"similarity"`
}

// BuildRoundIndex renders key 2D diagram snapshots per round (using scouting.RenderRoundDiagram),
// tags each round via Gemini Decision 1, and embeds interleaved text+PNGs via Gemini Embedding 2.
func BuildRoundIndex(ctx context.Context, client *GeminiClient, bundle *replay.Bundle, matchLabel string, dim int) (*RoundIndex, error) {
	if bundle == nil {
		return nil, fmt.Errorf("replay bundle is nil")
	}
	if dim <= 0 {
		dim = DefaultEmbedDim
	}
	analysis := scouting.Analyze(bundle)

	opByRound := map[int][]string{}
	for _, op := range analysis.OpUsage {
		opByRound[op.RoundNumber] = append(opByRound[op.RoundNumber], fmt.Sprintf("%s(%s %s)", op.AgentName, op.Side, op.Weapon))
	}

	idx := &RoundIndex{
		Version:      1,
		ReplayID:     analysis.ReplayID,
		MatchLabel:   matchLabel,
		MapCode:      analysis.MapCode,
		IndexedAtUTC: time.Now().UTC(),
		EmbedModel:   DefaultEmbedModel,
		EmbedDim:     dim,
		Rounds:       make([]IndexedRound, 0, len(analysis.RoundSummary)),
	}

	for _, rs := range analysis.RoundSummary {
		// Render up to 3 key 2D trajectory snapshots: early (12s), mid (38s), late/post-plant (68s).
		var pngs [][]byte
		for _, atSec := range sampleRoundTimestamps(rs.DurationSec) {
			if diag, err := scouting.RenderRoundDiagram(bundle, rs.RoundNumber, atSec); err == nil && len(diag.PNG) > 0 {
				pngs = append(pngs, diag.PNG)
			}
		}

		summary := buildRoundSummaryText(analysis, rs, matchLabel, opByRound[rs.RoundNumber])

		var rd RoundDecision
		if client != nil {
			dec, err := client.ClassifyRoundVisual(ctx, summary, pngs)
			if err != nil {
				return nil, fmt.Errorf("classify round %d: %w", rs.RoundNumber, err)
			}
			rd = dec
		}

		enrichedText := summary
		if rd.AttackStyle != "" || rd.DefenseStyle != "" {
			enrichedText += fmt.Sprintf(" | AttackStyle: %s | DefenseStyle: %s", rd.AttackStyle, rd.DefenseStyle)
		}

		var vec []float32
		if client != nil {
			v, err := client.EmbedRoundVisual(ctx, enrichedText, pngs, dim)
			if err != nil {
				return nil, fmt.Errorf("embed round %d: %w", rs.RoundNumber, err)
			}
			vec = v
		}

		idx.Rounds = append(idx.Rounds, IndexedRound{
			ReplayID:     analysis.ReplayID,
			MatchLabel:   matchLabel,
			MapCode:      analysis.MapCode,
			RoundNumber:  rs.RoundNumber,
			WinningSide:  rs.WinningSide,
			PlantSite:    rs.PlantSite,
			Kills:        rs.Kills,
			DurationSec:  rs.DurationSec,
			AttackStyle:  rd.AttackStyle,
			DefenseStyle: rd.DefenseStyle,
			IsNotable:    rd.IsNotable,
			SummaryText:  enrichedText,
			Embedding:    vec,
		})
	}
	return idx, nil
}

func sampleRoundTimestamps(durSec float64) []float64 {
	if durSec <= 20 {
		return []float64{durSec * 0.5}
	}
	if durSec <= 45 {
		return []float64{10, durSec * 0.7}
	}
	return []float64{12, 38, minFloat(68, durSec-5)}
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func buildRoundSummaryText(a *scouting.Analysis, rs scouting.RoundSummaryItem, matchLabel string, ops []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "VALORANT 2D Replay Round %d", rs.RoundNumber)
	if matchLabel != "" {
		fmt.Fprintf(&b, " | Match: %s", matchLabel)
	}
	if a.MapCode != "" {
		fmt.Fprintf(&b, " | Map: %s", a.MapCode)
	}
	if rs.PlantSite != "" {
		fmt.Fprintf(&b, " | SpikePlanted: %s", rs.PlantSite)
	}
	if rs.WinningSide != "" {
		fmt.Fprintf(&b, " | Winner: %s (%s)", rs.WinningSide, rs.Result)
	}
	fmt.Fprintf(&b, " | Kills: %d | Duration: %.0fs", rs.Kills, rs.DurationSec)
	if len(ops) > 0 {
		fmt.Fprintf(&b, " | OpBuy: %s", strings.Join(ops, ", "))
	}
	return b.String()
}

// SearchRoundsByText runs natural-language search (e.g. "アセントBリテイクでスキル合わせが決まったラウンド")
// across all indexed 2D replays.
func SearchRoundsByText(ctx context.Context, client *GeminiClient, indexes []*RoundIndex, query string, filter RoundSearchFilter) ([]RoundSearchHit, error) {
	qvec, err := client.EmbedQuery(ctx, query, DefaultEmbedDim)
	if err != nil {
		return nil, err
	}
	return SearchRoundsByVector(indexes, qvec, filter), nil
}

// FindSimilarRounds implements Replay-to-Replay search: given a target round, finds the most similar
// 2D tactical situations across other indexed matches (e.g. how other teams countered the same execute).
func FindSimilarRounds(indexes []*RoundIndex, targetReplayID string, targetRoundNum int, filter RoundSearchFilter) ([]RoundSearchHit, error) {
	var targetVec []float32
	for _, idx := range indexes {
		if idx.ReplayID != targetReplayID {
			continue
		}
		for _, r := range idx.Rounds {
			if r.RoundNumber == targetRoundNum && len(r.Embedding) > 0 {
				targetVec = r.Embedding
				break
			}
		}
	}
	if len(targetVec) == 0 {
		return nil, fmt.Errorf("target round %s#%d not found or has no embedding", targetReplayID, targetRoundNum)
	}
	// By default skip the exact same round; callers can also set ExcludeReplayID to search only other matches.
	rawHits := SearchRoundsByVector(indexes, targetVec, RoundSearchFilter{
		MapCode:         filter.MapCode,
		AttackStyle:     filter.AttackStyle,
		DefenseStyle:    filter.DefenseStyle,
		PlantSite:       filter.PlantSite,
		ExcludeReplayID: filter.ExcludeReplayID,
		TopK:            maxInt(filter.TopK, 5) + 1,
	})
	var out []RoundSearchHit
	for _, h := range rawHits {
		if h.Round.ReplayID == targetReplayID && h.Round.RoundNumber == targetRoundNum {
			continue
		}
		out = append(out, h)
		if filter.TopK > 0 && len(out) >= filter.TopK {
			break
		}
	}
	return out, nil
}

// SearchRoundsByVector runs Pure Go cosine similarity across loaded RoundIndexes.
func SearchRoundsByVector(indexes []*RoundIndex, queryVec []float32, filter RoundSearchFilter) []RoundSearchHit {
	topK := filter.TopK
	if topK <= 0 {
		topK = 5
	}
	var hits []RoundSearchHit
	for _, idx := range indexes {
		if filter.ExcludeReplayID != "" && idx.ReplayID == filter.ExcludeReplayID {
			continue
		}
		if filter.MapCode != "" && !strings.EqualFold(idx.MapCode, filter.MapCode) {
			continue
		}
		for _, r := range idx.Rounds {
			if len(r.Embedding) == 0 {
				continue
			}
			if filter.AttackStyle != "" && !strings.EqualFold(r.AttackStyle, filter.AttackStyle) {
				continue
			}
			if filter.DefenseStyle != "" && !strings.EqualFold(r.DefenseStyle, filter.DefenseStyle) {
				continue
			}
			if filter.PlantSite != "" && !strings.EqualFold(r.PlantSite, filter.PlantSite) {
				continue
			}
			hits = append(hits, RoundSearchHit{
				Round:      r,
				Similarity: CosineSimilarity(queryVec, r.Embedding),
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Similarity > hits[j].Similarity })
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits
}

func SaveRoundIndex(path string, idx *RoundIndex) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func LoadRoundDir(dir string) ([]*RoundIndex, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []*RoundIndex
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "rounds_") || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var idx RoundIndex
		if err := json.Unmarshal(b, &idx); err == nil && len(idx.Rounds) > 0 {
			out = append(out, &idx)
		}
	}
	return out, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

package watchparty

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// IndexOptions controls the Decision 1 -> Embedding 2 indexing pipeline.
type IndexOptions struct {
	YTDLPPath         string
	FFmpegPath        string
	WorkDir           string
	StartSec          int
	DurationSec       int
	ChunkSec          int
	DowntimeThreshold float64 // skip Embedding 2 when DowntimeProb >= threshold (default 0.65)
	EmbedDim          int
}

// BuildTrackIndex runs the full pipeline: partial HLS audio pull -> Decision 1 downtime filter -> Embedding 2.
func BuildTrackIndex(ctx context.Context, client *GeminiClient, q MatchQuery, cand CandidateVOD, opts IndexOptions) (*TrackIndex, error) {
	if opts.ChunkSec <= 0 {
		opts.ChunkSec = 60
	}
	if opts.DowntimeThreshold <= 0 {
		opts.DowntimeThreshold = 0.65
	}
	if opts.EmbedDim <= 0 {
		opts.EmbedDim = DefaultEmbedDim
	}

	chunks, err := ExtractAudioChunks(ctx, opts.YTDLPPath, opts.FFmpegPath, cand.URL, opts.WorkDir, opts.StartSec, opts.DurationSec, opts.ChunkSec)
	if err != nil {
		return nil, err
	}

	matchLabel := strings.TrimSpace(fmt.Sprintf("%s vs %s", q.TeamA, q.TeamB))
	if q.Event != "" {
		matchLabel = fmt.Sprintf("%s (%s)", matchLabel, q.Event)
	}
	metaPrefix := fmt.Sprintf("VALORANT VCT Watch Party by %s | Match: %s", cand.Channel, matchLabel)
	if q.MapName != "" {
		metaPrefix += " | Map: " + q.MapName
	}

	idx := &TrackIndex{
		Version:      1,
		MatchID:      q.MatchID,
		MatchLabel:   matchLabel,
		MapName:      q.MapName,
		Streamer:     cand.Channel,
		Platform:     cand.Platform,
		Language:     cand.Language,
		SourceURL:    cand.URL,
		IndexedAtUTC: time.Now().UTC(),
		EmbedModel:   DefaultEmbedModel,
		EmbedDim:     opts.EmbedDim,
		TotalChunks:  len(chunks),
	}

	for _, ch := range chunks {
		mp3Bytes, err := os.ReadFile(ch.Path)
		if err != nil {
			continue
		}
		dec, err := client.ClassifyAudioChunk(ctx, mp3Bytes)
		if err != nil {
			return nil, fmt.Errorf("classify chunk %d: %w", ch.Index, err)
		}

		seg := Segment{
			ID:             fmt.Sprintf("%s_%04d", cand.ID, ch.Index),
			VODOffsetSec:   ch.VODOffsetSec,
			DurationSec:    ch.DurationSec,
			MatchOffsetSec: ch.VODOffsetSec - opts.StartSec,
			DeepLinkURL:    BuildDeepLink(cand.Platform, cand.URL, ch.VODOffsetSec),
			DowntimeProb:   dec.DowntimeProb,
			TacticalProb:   dec.TacticalProb,
			Topic:          dec.Topic,
			DecisionTokens: dec.InputTokens,
		}

		// Filter out pure downtime/breaks BEFORE paying for Embedding 2 audio tokens.
		if dec.DowntimeProb < opts.DowntimeThreshold && dec.Topic != "downtime" {
			vec, err := client.EmbedAudioChunk(ctx, metaPrefix+" | Topic: "+dec.Topic, mp3Bytes, opts.EmbedDim)
			if err != nil {
				return nil, fmt.Errorf("embed chunk %d: %w", ch.Index, err)
			}
			seg.Embedding = vec
			idx.KeptChunks++
		}
		idx.Segments = append(idx.Segments, seg)
	}
	return idx, nil
}

// SaveTrackIndex writes a portable TrackIndex JSON (compatible with %APPDATA%\vlreplay\watchparty\).
func SaveTrackIndex(path string, idx *TrackIndex) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// LoadTrackDir loads all *.json watch-party track indexes from a directory.
func LoadTrackDir(dir string) ([]*TrackIndex, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var tracks []*TrackIndex
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var t TrackIndex
		if err := json.Unmarshal(b, &t); err == nil && len(t.Segments) > 0 {
			tracks = append(tracks, &t)
		}
	}
	return tracks, nil
}

// SearchFilter narrows cross-lingual search results for coach/analyst workflows.
type SearchFilter struct {
	Topic    string
	Streamer string
	TopK     int
}

// SearchTracks runs Pure Go cosine similarity across loaded TrackIndexes (no CGO / external vector DB).
func SearchTracks(tracks []*TrackIndex, queryVec []float32, filter SearchFilter) []SearchHit {
	topK := filter.TopK
	if topK <= 0 {
		topK = 5
	}
	var hits []SearchHit
	for _, t := range tracks {
		if filter.Streamer != "" && !strings.EqualFold(t.Streamer, filter.Streamer) {
			continue
		}
		for _, seg := range t.Segments {
			if len(seg.Embedding) == 0 {
				continue
			}
			if filter.Topic != "" && !strings.EqualFold(seg.Topic, filter.Topic) {
				continue
			}
			sim := CosineSimilarity(queryVec, seg.Embedding)
			hits = append(hits, SearchHit{
				Track:      t,
				Streamer:   t.Streamer,
				Platform:   t.Platform,
				Language:   t.Language,
				MatchLabel: t.MatchLabel,
				Segment:    seg,
				Similarity: sim,
			})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].Similarity > hits[j].Similarity })
	if len(hits) > topK {
		hits = hits[:topK]
	}
	return hits
}

func CosineSimilarity(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

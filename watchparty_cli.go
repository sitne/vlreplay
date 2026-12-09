package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/hudocr"
	"github.com/sitne/vlreplay/internal/library"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/scouting"
	"github.com/sitne/vlreplay/internal/watchparty"
)

func readGeminiAPIKey() string {
	if k := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); k != "" {
		return k
	}
	if k := strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")); k != "" {
		return k
	}
	fi, err := os.Stdin.Stat()
	if err == nil && (fi.Mode()&os.ModeCharDevice) == 0 {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		return strings.TrimSpace(line)
	}
	return ""
}

func runWatchPartyCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vlreplay watchparty <discover|index|search|index-rounds|search-rounds|similar-rounds|sync|enrich-playbook> [flags]")
	}
	ctx := context.Background()
	paths := bootstrapPaths()
	wpDir := filepath.Join(paths.DataDir, "watchparty")

	loadBundle := func(id string) (*replay.Bundle, error) {
		lib := library.NewStore(paths)
		ast := assets.NewStore(paths)
		loaded, err := lib.LoadReplay(id)
		if err != nil {
			return nil, err
		}
		meta, _ := ast.GetMetadata()
		return replay.Load(loaded, meta)
	}

	switch args[0] {
	case "discover":
		fs := flag.NewFlagSet("discover", flag.ContinueOnError)
		teamA := fs.String("teamA", "", "Team A")
		teamB := fs.String("teamB", "", "Team B")
		event := fs.String("event", "", "Event name")
		ytFallback := fs.Bool("yt-fallback", true, "Enable open YouTube search fallback")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cands, err := watchparty.Discover(ctx, watchparty.MatchQuery{
			TeamA: *teamA, TeamB: *teamB, Event: *event,
		}, watchparty.DiscoverOptions{YouTubeFallback: *ytFallback, MaxPerChannel: 5})
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(cands)

	case "index":
		fs := flag.NewFlagSet("index", flag.ContinueOnError)
		vodURL := fs.String("url", "", "Twitch/YouTube VOD URL")
		streamer := fs.String("streamer", "Sliggy", "Streamer name")
		platform := fs.String("platform", "twitch", "twitch|youtube")
		lang := fs.String("lang", "en", "Language code")
		matchID := fs.String("match-id", "match", "Match ID")
		teamA := fs.String("teamA", "", "Team A")
		teamB := fs.String("teamB", "", "Team B")
		startSec := fs.Int("start", 3600, "Start offset seconds")
		durSec := fs.Int("dur", 600, "Duration seconds")
		outDir := fs.String("out", wpDir, "Output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		apiKey := readGeminiAPIKey()
		if apiKey == "" {
			return errors.New("GEMINI_API_KEY or GOOGLE_API_KEY is required")
		}
		client := watchparty.NewGeminiClient(apiKey)
		idx, err := watchparty.BuildTrackIndex(ctx, client,
			watchparty.MatchQuery{MatchID: *matchID, TeamA: *teamA, TeamB: *teamB},
			watchparty.CandidateVOD{ID: strings.ToLower(*streamer), Platform: *platform, Channel: *streamer, Language: *lang, URL: *vodURL},
			watchparty.IndexOptions{WorkDir: filepath.Join(*outDir, "_work"), StartSec: *startSec, DurationSec: *durSec, ChunkSec: 60},
		)
		if err != nil {
			return err
		}
		outPath := filepath.Join(*outDir, fmt.Sprintf("track_%s_%s.json", *matchID, strings.ToLower(*streamer)))
		if err := watchparty.SaveTrackIndex(outPath, idx); err != nil {
			return err
		}
		fmt.Printf("saved %s (total=%d kept=%d)\n", outPath, idx.TotalChunks, idx.KeptChunks)
		return nil

	case "sync":
		fs := flag.NewFlagSet("sync", flag.ContinueOnError)
		replayID := fs.String("replay", "", "Replay ID in vlreplay library")
		trackPath := fs.String("track", "", "TrackIndex JSON path")
		startSec := fs.Int("start", 3600, "VOD start seconds")
		durSec := fs.Int("dur", 600, "VOD duration seconds")
		stepSec := fs.Int("step", 15, "Frame sample step seconds")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		b, err := loadBundle(*replayID)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(*trackPath)
		if err != nil {
			return err
		}
		var track watchparty.TrackIndex
		if err := json.Unmarshal(raw, &track); err != nil {
			return err
		}
		ocrReader, err := hudocr.Open(ctx, paths.DataDir)
		if err != nil {
			return err
		}
		defer ocrReader.Close()
		samples, err := watchparty.ProbeWatchPartyScores(ctx, "", "", ocrReader, track.SourceURL, filepath.Join(wpDir, "_sync"), *startSec, *durSec, *stepSec)
		if err != nil {
			return err
		}
		anchors := watchparty.BuildRoundAnchors(scouting.Analyze(b))
		track.Segments = watchparty.SyncSegmentsToRounds(anchors, samples, track.Segments)
		if err := watchparty.SaveTrackIndex(*trackPath, &track); err != nil {
			return err
		}
		fmt.Printf("synced %d segments against %d rounds (%d OCR samples)\n", len(track.Segments), len(anchors), len(samples))
		return nil

	case "search":
		fs := flag.NewFlagSet("search", flag.ContinueOnError)
		dir := fs.String("dir", wpDir, "Watch-party index directory")
		query := fs.String("q", "", "Natural language query (JA/EN)")
		topic := fs.String("topic", "", "Optional topic filter")
		streamer := fs.String("streamer", "", "Optional streamer filter")
		topK := fs.Int("k", 5, "Top K results")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		apiKey := readGeminiAPIKey()
		if apiKey == "" {
			return errors.New("GEMINI_API_KEY or GOOGLE_API_KEY is required")
		}
		tracks, err := watchparty.LoadTrackDir(*dir)
		if err != nil {
			return err
		}
		client := watchparty.NewGeminiClient(apiKey)
		qvec, err := client.EmbedQuery(ctx, *query, watchparty.DefaultEmbedDim)
		if err != nil {
			return err
		}
		hits := watchparty.SearchTracks(tracks, qvec, watchparty.SearchFilter{Topic: *topic, Streamer: *streamer, TopK: *topK})
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)

	case "index-rounds":
		fs := flag.NewFlagSet("index-rounds", flag.ContinueOnError)
		replayID := fs.String("replay", "", "Replay ID in vlreplay library")
		label := fs.String("label", "", "Optional match label")
		outDir := fs.String("out", wpDir, "Output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		apiKey := readGeminiAPIKey()
		if apiKey == "" {
			return errors.New("GEMINI_API_KEY or GOOGLE_API_KEY is required")
		}
		b, err := loadBundle(*replayID)
		if err != nil {
			return err
		}
		client := watchparty.NewGeminiClient(apiKey)
		idx, err := watchparty.BuildRoundIndex(ctx, client, b, *label, watchparty.DefaultEmbedDim)
		if err != nil {
			return err
		}
		outPath := filepath.Join(*outDir, fmt.Sprintf("rounds_%s.json", *replayID))
		if err := watchparty.SaveRoundIndex(outPath, idx); err != nil {
			return err
		}
		fmt.Printf("indexed %d rounds -> %s\n", len(idx.Rounds), outPath)
		return nil

	case "search-rounds":
		fs := flag.NewFlagSet("search-rounds", flag.ContinueOnError)
		dir := fs.String("dir", wpDir, "Round index directory")
		query := fs.String("q", "", "Natural language round query (JA/EN)")
		mapCode := fs.String("map", "", "Optional map filter")
		attackStyle := fs.String("attack", "", "Optional attack style filter")
		topK := fs.Int("k", 5, "Top K results")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		apiKey := readGeminiAPIKey()
		if apiKey == "" {
			return errors.New("GEMINI_API_KEY or GOOGLE_API_KEY is required")
		}
		indexes, err := watchparty.LoadRoundDir(*dir)
		if err != nil {
			return err
		}
		client := watchparty.NewGeminiClient(apiKey)
		hits, err := watchparty.SearchRoundsByText(ctx, client, indexes, *query, watchparty.RoundSearchFilter{
			MapCode: *mapCode, AttackStyle: *attackStyle, TopK: *topK,
		})
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)

	case "similar-rounds":
		fs := flag.NewFlagSet("similar-rounds", flag.ContinueOnError)
		dir := fs.String("dir", wpDir, "Round index directory")
		replayID := fs.String("replay", "", "Target replay ID")
		roundNum := fs.Int("round", 1, "Target 1-based round number")
		otherOnly := fs.Bool("other-matches", false, "Exclude rounds from the same replay")
		topK := fs.Int("k", 5, "Top K results")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		indexes, err := watchparty.LoadRoundDir(*dir)
		if err != nil {
			return err
		}
		exclude := ""
		if *otherOnly {
			exclude = *replayID
		}
		hits, err := watchparty.FindSimilarRounds(indexes, *replayID, *roundNum, watchparty.RoundSearchFilter{
			ExcludeReplayID: exclude, TopK: *topK,
		})
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(hits)

	case "enrich-playbook":
		fs := flag.NewFlagSet("enrich-playbook", flag.ContinueOnError)
		pbPath := fs.String("playbook", "", "Path to canonical scouting playbook.json")
		roundsPath := fs.String("rounds", "", "Optional RoundIndex JSON path")
		tracksDir := fs.String("tracks-dir", wpDir, "Watch-party TrackIndex directory")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		pbBytes, err := os.ReadFile(*pbPath)
		if err != nil {
			return err
		}
		pb, err := scouting.ValidatePlaybook(pbBytes)
		if err != nil {
			return err
		}
		var roundIdx *watchparty.RoundIndex
		if *roundsPath != "" {
			if rb, err := os.ReadFile(*roundsPath); err == nil {
				var r watchparty.RoundIndex
				if json.Unmarshal(rb, &r) == nil {
					roundIdx = &r
				}
			}
		}
		tracks, _ := watchparty.LoadTrackDir(*tracksDir)
		ep := watchparty.EnrichPlaybook(pb, roundIdx, tracks)
		fmt.Print(watchparty.RenderEnrichedPlaybookMarkdown(ep))
		return nil

	default:
		return fmt.Errorf("unknown watchparty subcommand: %s", args[0])
	}
}

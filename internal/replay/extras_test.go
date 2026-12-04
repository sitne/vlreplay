package replay

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

// v2tLibraryDir returns the sibling v2t workspace's library root (the parent of
// the matches directory v2tMatchesDir resolves), skipping the test where the
// workspace is not checked out.
func v2tLibraryDir(t *testing.T) string {
	t.Helper()
	return filepath.Dir(v2tMatchesDir(t))
}

// loadRealV2TExtras loads one real v2t replay through the library store, so the
// companion JSON is wired exactly as the app's LoadReplay path wires it, then
// parses its extras.
func loadRealV2TExtras(t *testing.T, id string) (*library.LoadedReplay, *Bundle, *Extras) {
	t.Helper()
	libDir := v2tLibraryDir(t)
	store := library.NewStore(config.Paths{V2TLibraryDir: libDir})
	loaded, err := store.LoadReplay(id)
	if err != nil {
		t.Skipf("load replay %q from %s: %v", id, libDir, err)
	}
	if len(loaded.AnalyticsJSON) == 0 || len(loaded.TimingJSON) == 0 {
		t.Skipf("replay %q has no analytics/timing companions", id)
	}
	bundle, err := LoadV2T(loaded.RawJSON, loaded.Source, nil)
	if err != nil {
		t.Fatalf("LoadV2T(%s): %v", id, err)
	}
	extras, err := LoadExtras(loaded, bundle, config.Paths{V2TLibraryDir: libDir})
	if err != nil {
		t.Fatalf("LoadExtras(%s): %v", id, err)
	}
	return loaded, bundle, extras
}

// TestLoadExtrasRealV2T parses a real four-round v2t replay's analytics,
// timing, slides and bundle-derived extras.
func TestLoadExtrasRealV2T(t *testing.T) {
	const id = "94dbf607c284"
	loaded, bundle, extras := loadRealV2TExtras(t, id)
	if len(extras.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", extras.Warnings)
	}
	if extras.Analytics == nil {
		t.Fatal("analytics = nil")
	}
	t.Logf("loaded %s: analytics rounds=%d, timeline=%d, swings=%d, slides=%d",
		id, len(extras.Analytics.Rounds), len(extras.Analytics.Rounds[0].WinProbTimeline),
		len(extras.Analytics.Rounds[0].KeySwings), len(extras.Slides))

	// ---- analytics document and per-round fields ----
	if extras.Analytics.Map != "lotus" {
		t.Errorf("analytics map = %q, want lotus", extras.Analytics.Map)
	}
	if len(bundle.Rounds) != 4 {
		t.Fatalf("bundle rounds = %d, want 4", len(bundle.Rounds))
	}
	if extras.Analytics.NRounds != len(bundle.Rounds) {
		t.Errorf("analytics nRounds = %d, bundle rounds = %d", extras.Analytics.NRounds, len(bundle.Rounds))
	}
	if len(extras.Analytics.Rounds) != len(bundle.Rounds) {
		t.Fatalf("analytics rounds = %d, want %d", len(extras.Analytics.Rounds), len(bundle.Rounds))
	}
	for i := range extras.Analytics.Rounds {
		if roundNum := extras.Analytics.Rounds[i].RoundNum; roundNum <= 0 {
			t.Errorf("rounds[%d].roundNum = %d, want > 0", i, roundNum)
		}
	}

	round1 := extras.AnalyticsRound(1)
	if round1 == nil {
		t.Fatal("AnalyticsRound(1) = nil")
	}
	if round1.AttackerTeam != "A" {
		t.Errorf("round 1 attackerTeam = %q, want A", round1.AttackerTeam)
	}
	if round1.BuyTypeA != "pistol" || round1.BuyTypeB != "pistol" {
		t.Errorf("round 1 buy types = %q/%q, want pistol/pistol", round1.BuyTypeA, round1.BuyTypeB)
	}
	if len(round1.WinProbTimeline) == 0 {
		t.Fatal("round 1 winProbTimeline is empty")
	}
	firstPoint := round1.WinProbTimeline[0]
	if firstPoint.T != 28_600 {
		t.Errorf("first winProb t = %d, want the round's freezetime end 28600", firstPoint.T)
	}
	if firstPoint.AliveAtk != 5 || firstPoint.AliveDef != 5 || firstPoint.Planted {
		t.Errorf("first winProb point = %+v, want a 5v5 unplanted round start", firstPoint)
	}
	if last := round1.WinProbTimeline[len(round1.WinProbTimeline)-1]; last.T <= firstPoint.T {
		t.Errorf("last winProb t = %d, want > %d", last.T, firstPoint.T)
	}
	if len(round1.KeySwings) == 0 {
		t.Fatal("round 1 keySwings is empty")
	}
	for i, swing := range round1.KeySwings {
		if swing.T <= 0 {
			t.Errorf("keySwings[%d].t = %d, want > 0", i, swing.T)
		}
		if swing.Kind == "" {
			t.Errorf("keySwings[%d].kind is empty", i)
		}
		if swing.Description == "" {
			t.Errorf("keySwings[%d].description is empty", i)
		}
		if swing.DeltaWinProb == 0 {
			t.Errorf("keySwings[%d].deltaWinProb = 0, want a real probability delta", i)
		}
	}
	sawEliminated := false
	for _, swing := range round1.KeySwings {
		if strings.Contains(swing.Description, " eliminated ") {
			sawEliminated = true
			break
		}
	}
	if !sawEliminated {
		t.Error("no round 1 swing uses the '<killer> eliminated <victim>' template")
	}

	classification := round1.Classification
	if classification == nil {
		t.Fatal("round 1 classification = nil")
	}
	checks := map[string]struct{ got, want string }{
		"econMatchupAtk": {classification.EconMatchupAtk, "pistol"},
		"econMatchupDef": {classification.EconMatchupDef, "pistol"},
		"atkFormation":   {classification.AtkFormation, "5-0-0"},
		"defFormation":   {classification.DefFormation, "2-1-2"},
		"targetSite":     {classification.TargetSite, "A"},
	}
	for field, check := range checks {
		if check.got != check.want {
			t.Errorf("round 1 classification %s = %q, want %q", field, check.got, check.want)
		}
	}
	if classification.AtkShape == "" || classification.DefShape == "" {
		t.Errorf("shape tags empty: atk=%q def=%q", classification.AtkShape, classification.DefShape)
	}
	if !strings.Contains(classification.StateText, "Map: lotus") {
		t.Errorf("stateText = %q, want a 'Map: lotus' summary", classification.StateText)
	}
	if classification.PlantSite != "" {
		t.Errorf("round 1 plantSite = %q, want empty (no plant)", classification.PlantSite)
	}
	if playbook := extras.Analytics.PlaybookSummary; len(playbook) > 0 {
		if playbook[0].Team == "" || playbook[0].Side == "" || playbook[0].WinRate < 0 {
			t.Errorf("playbookSummary[0] = %+v, want team/side/winRate", playbook[0])
		}
	}

	// ---- timing document ----
	if extras.Timing == nil {
		t.Fatal("timing = nil")
	}
	if !strings.Contains(extras.Timing.Video, "videos") {
		t.Errorf("timing video = %q, want the VOD path", extras.Timing.Video)
	}
	if len(extras.Timing.Rounds) != len(bundle.Rounds) {
		t.Errorf("timing rounds = %d, want %d", len(extras.Timing.Rounds), len(bundle.Rounds))
	}
	for i := 1; i <= len(bundle.Rounds); i++ {
		key := strconv.Itoa(i)
		round, ok := extras.Timing.Rounds[key]
		if !ok {
			t.Errorf("timing rounds[%q] missing", key)
			continue
		}
		if round.StartSec < 0 || round.EndSec <= round.StartSec {
			t.Errorf("timing rounds[%q] = %+v, want 0 <= start < end", key, round)
		}
		if round.BuyEndSec < round.StartSec || round.BuyEndSec > round.EndSec {
			t.Errorf("timing rounds[%q] buyEnd = %v outside [%v, %v]", key, round.BuyEndSec, round.StartSec, round.EndSec)
		}
	}
	if round1Timing := extras.Timing.Rounds["1"]; round1Timing.PlantSec != nil {
		t.Errorf("timing round 1 plantSec = %v, want nil", *round1Timing.PlantSec)
	}

	// ---- bundle-derived wiring ----
	if len(extras.RoundTimeOffsets) != len(bundle.Rounds) {
		t.Fatalf("roundTimeOffsets = %v, want %d entries", extras.RoundTimeOffsets, len(bundle.Rounds))
	}
	for i := range bundle.Rounds {
		if extras.RoundTimeOffsets[i] != bundle.Rounds[i].ResetMs {
			t.Errorf("roundTimeOffsets[%d] = %d, want ResetMs %d", i, extras.RoundTimeOffsets[i], bundle.Rounds[i].ResetMs)
		}
	}
	if extras.RoundTimeOffsets[0] != 0 {
		t.Errorf("roundTimeOffsets[0] = %d, want 0", extras.RoundTimeOffsets[0])
	}
	for i := 1; i < len(extras.RoundTimeOffsets); i++ {
		if extras.RoundTimeOffsets[i] <= extras.RoundTimeOffsets[i-1] {
			t.Errorf("roundTimeOffsets not increasing at %d: %v", i, extras.RoundTimeOffsets)
		}
	}
	if len(extras.DefaultCustomNames) != len(bundle.Players) {
		t.Errorf("defaultCustomNames = %d names, want %d players", len(extras.DefaultCustomNames), len(bundle.Players))
	}
	for subject, name := range extras.DefaultCustomNames {
		if !strings.HasPrefix(subject, "v2t_") || name == "" {
			t.Errorf("defaultCustomNames[%q] = %q, want a v2t_<actorId> subject and a roster name", subject, name)
		}
	}

	// ---- slides companion ----
	if len(loaded.SlidesJSON) == 0 {
		t.Fatal("loaded slides JSON is empty")
	}
	if len(extras.Slides) == 0 {
		t.Fatal("slides = 0, want the real manifest's slides")
	}
	wantSlidesDir := filepath.Join(v2tLibraryDir(t), "slides", id)
	if filepath.Clean(extras.SlidesDir) != filepath.Clean(wantSlidesDir) {
		t.Errorf("slidesDir = %q, want %q", extras.SlidesDir, wantSlidesDir)
	}
	if info, err := os.Stat(extras.SlidesDir); err != nil || !info.IsDir() {
		t.Errorf("slidesDir %q is not a directory: %v", extras.SlidesDir, err)
	}
	prevRound, prevSeq := 0, -1
	for i, slide := range extras.Slides {
		if slide.Round < 1 {
			t.Errorf("slides[%d].round = %d, want 1-based", i, slide.Round)
		}
		if slide.Round < prevRound || (slide.Round == prevRound && slide.Seq < prevSeq) {
			t.Errorf("slides not ordered by (round, seq) at %d: %+v", i, slide)
		}
		prevRound, prevSeq = slide.Round, slide.Seq
		if slide.File == "" {
			t.Errorf("slides[%d].file is empty", i)
		}
	}
	if first := extras.Slides[0]; first.Round != 1 || first.Label == "" {
		t.Errorf("slides[0] = %+v, want round 1 with the manifest title as label", first)
	}
	if first := extras.Slides[0]; first.TMs == nil || *first.TMs != 30_600 {
		t.Errorf("slides[0].tMs = %v, want the manifest's 30600", first.TMs)
	}
	for i := 0; i < len(extras.Slides) && i < 3; i++ {
		path := filepath.Join(extras.SlidesDir, extras.Slides[i].File)
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			t.Errorf("slides[%d] image %q missing: %v", i, path, err)
		}
	}

	// ---- localized swing view ----
	swings := extras.LocalizedSwings(1)
	if len(swings) != len(round1.KeySwings) {
		t.Fatalf("LocalizedSwings(1) = %d, want %d", len(swings), len(round1.KeySwings))
	}
	for i, swing := range swings {
		raw := round1.KeySwings[i]
		if swing.T != raw.T || swing.DeltaWinProb != raw.DeltaWinProb {
			t.Errorf("LocalizedSwings(1)[%d] = %+v, want t=%d delta=%v", i, swing, raw.T, raw.DeltaWinProb)
		}
		if swing.Text == "" {
			t.Errorf("LocalizedSwings(1)[%d].text is empty", i)
		}
		if strings.Contains(raw.Description, " eliminated ") {
			if swing.Text == raw.Description || !strings.Contains(swing.Text, " を倒した") {
				t.Errorf("LocalizedSwings(1)[%d].text = %q, want the Japanese kill template", i, swing.Text)
			}
		}
	}
}

// TestRealAnalyticsCompanionsParse parses every analytics companion present in
// the real v2t library, checking the document invariants and that parsing stays
// warning-free for real producer output.
func TestRealAnalyticsCompanionsParse(t *testing.T) {
	matchesDir := v2tMatchesDir(t)
	entries, err := os.ReadDir(matchesDir)
	if err != nil {
		t.Fatalf("read %s: %v", matchesDir, err)
	}
	parsed := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, "_analytics.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(matchesDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		id := strings.TrimSuffix(name, "_analytics.json")
		extras, err := LoadExtras(&library.LoadedReplay{ID: id, AnalyticsJSON: raw}, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras(%s): %v", name, err)
		}
		if len(extras.Warnings) != 0 {
			t.Errorf("%s: warnings = %v, want none", name, extras.Warnings)
		}
		doc := extras.Analytics
		if doc == nil {
			t.Errorf("%s: analytics = nil", name)
			continue
		}
		if doc.Map == "" {
			t.Errorf("%s: map is empty", name)
		}
		if doc.NRounds != len(doc.Rounds) {
			t.Errorf("%s: nRounds = %d, len(rounds) = %d", name, doc.NRounds, len(doc.Rounds))
		}
		if len(doc.Rounds) == 0 {
			t.Errorf("%s: rounds is empty", name)
		}
		parsed++
	}
	if parsed == 0 {
		t.Skip("no real *_analytics.json companions in the v2t library")
	}
}

// TestRealTimingCompanionsParse parses every timing companion in the real v2t
// library and checks the per-round seconds.
func TestRealTimingCompanionsParse(t *testing.T) {
	matchesDir := v2tMatchesDir(t)
	entries, err := os.ReadDir(matchesDir)
	if err != nil {
		t.Fatalf("read %s: %v", matchesDir, err)
	}
	parsed := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, "_timing.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(matchesDir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		id := strings.TrimSuffix(name, "_timing.json")
		extras, err := LoadExtras(&library.LoadedReplay{ID: id, TimingJSON: raw}, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras(%s): %v", name, err)
		}
		if len(extras.Warnings) != 0 {
			t.Errorf("%s: warnings = %v, want none", name, extras.Warnings)
		}
		doc := extras.Timing
		if doc == nil {
			t.Errorf("%s: timing = nil", name)
			continue
		}
		if len(doc.Rounds) == 0 {
			t.Errorf("%s: rounds is empty", name)
		}
		for key, round := range doc.Rounds {
			roundNum, err := strconv.Atoi(key)
			if err != nil || roundNum < 1 {
				t.Errorf("%s: round key %q is not a 1-based round number", name, key)
			}
			if round.EndSec <= round.StartSec {
				t.Errorf("%s: round %s start=%v end=%v, want end > start", name, key, round.StartSec, round.EndSec)
			}
		}
		parsed++
	}
	if parsed == 0 {
		t.Skip("no real *_timing.json companions in the v2t library")
	}
}

// TestNormalizeSlidesJSONShapes ports the cases of
// src/lib/slides.test.ts to the Go normalizer.
func TestNormalizeSlidesJSONShapes(t *testing.T) {
	t.Run("flat array", func(t *testing.T) {
		got, err := NormalizeSlidesJSON([]byte(`[{"round":2,"tMs":1000,"file":"a.webp","label":"A"}]`))
		if err != nil {
			t.Fatalf("NormalizeSlidesJSON: %v", err)
		}
		want := []SlideEntry{{Round: 2, Seq: 0, TMs: ptr(int64(1000)), File: "a.webp", Label: "A"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("slides wrapper", func(t *testing.T) {
		got, err := NormalizeSlidesJSON([]byte(`{"slides":[{"round":1,"file":"b.webp"}]}`))
		if err != nil {
			t.Fatalf("NormalizeSlidesJSON: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d slides, want 1", len(got))
		}
		if got[0].File != "b.webp" || got[0].Round != 1 {
			t.Errorf("got %+v, want file b.webp in round 1", got[0])
		}
	})

	t.Run("v2t rounds manifest", func(t *testing.T) {
		raw := []byte(`{
			"version": 1,
			"slideCount": 3,
			"rounds": {
				"2": [
					{"index": 0, "kind": "start", "tMs": 30600, "title": "開始配置", "filename": "r02_s00_start.webp"},
					{"index": 1, "kind": "kill", "tMs": 34600, "title": "Ash → BuZz", "filename": "r02_s01_kill.webp"}
				],
				"1": [{"index": 0, "kind": "start", "tMs": 30600, "title": "開始配置", "filename": "r01_s00_start.webp"}]
			}
		}`)
		got, err := NormalizeSlidesJSON(raw)
		if err != nil {
			t.Fatalf("NormalizeSlidesJSON: %v", err)
		}
		if len(got) != 3 {
			t.Fatalf("got %d slides, want 3: %+v", len(got), got)
		}
		// Ordered by round, then seq, regardless of the manifest's key order.
		wantOrder := [][3]any{
			{1, 0, "r01_s00_start.webp"},
			{2, 0, "r02_s00_start.webp"},
			{2, 1, "r02_s01_kill.webp"},
		}
		for i, want := range wantOrder {
			if got[i].Round != want[0] || got[i].Seq != want[1] || got[i].File != want[2] {
				t.Errorf("slides[%d] = %+v, want round=%v seq=%v file=%v", i, got[i], want[0], want[1], want[2])
			}
		}
		last := got[2]
		if last.TMs == nil || *last.TMs != 34_600 || last.Kind != "kill" || last.Label != "Ash → BuZz" {
			t.Errorf("slides[2] = %+v, want tMs 34600, kind kill, label 'Ash → BuZz'", last)
		}
	})

	t.Run("unknown shapes are nil", func(t *testing.T) {
		for _, raw := range []string{"", "null", `"nope"`, `{"foo":1}`} {
			got, err := NormalizeSlidesJSON([]byte(raw))
			if err != nil {
				t.Errorf("NormalizeSlidesJSON(%q) error: %v", raw, err)
			}
			if got != nil {
				t.Errorf("NormalizeSlidesJSON(%q) = %+v, want nil", raw, got)
			}
		}
	})

	t.Run("non-object entries are skipped but keep their manifest index", func(t *testing.T) {
		got, err := NormalizeSlidesJSON([]byte(`{"rounds":{"1":[1,null,{"filename":"ok.webp"}]}}`))
		if err != nil {
			t.Fatalf("NormalizeSlidesJSON: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("got %d slides, want 1: %+v", len(got), got)
		}
		if got[0].File != "ok.webp" || got[0].Round != 1 || got[0].Seq != 2 {
			t.Errorf("got %+v, want file ok.webp, round 1, seq 2", got[0])
		}
	})

	t.Run("non-numeric round key falls back to round 1", func(t *testing.T) {
		got, err := NormalizeSlidesJSON([]byte(`{"rounds":{"x":[{"filename":"x.webp"}]}}`))
		if err != nil {
			t.Fatalf("NormalizeSlidesJSON: %v", err)
		}
		if len(got) != 1 || got[0].Round != 1 {
			t.Fatalf("got %+v, want one slide in round 1", got)
		}
	})

	t.Run("recognized but empty shapes stay empty, not nil", func(t *testing.T) {
		for _, raw := range []string{`[]`, `{"slides":[]}`, `{"rounds":{}}`} {
			got, err := NormalizeSlidesJSON([]byte(raw))
			if err != nil {
				t.Errorf("NormalizeSlidesJSON(%q) error: %v", raw, err)
			}
			if got == nil {
				t.Errorf("NormalizeSlidesJSON(%q) = nil, want an empty slice", raw)
			}
			if len(got) != 0 {
				t.Errorf("NormalizeSlidesJSON(%q) = %+v, want empty", raw, got)
			}
		}
	})

	t.Run("invalid JSON errors", func(t *testing.T) {
		if got, err := NormalizeSlidesJSON([]byte(`{`)); err == nil {
			t.Errorf("NormalizeSlidesJSON(`{`) = %+v, want an error", got)
		}
	})
}

// TestNormalizeRealSlideManifests normalizes every real slide manifest present
// and resolves its SlidesDir through LoadExtras.
func TestNormalizeRealSlideManifests(t *testing.T) {
	libDir := v2tLibraryDir(t)
	slidesRoot := filepath.Join(libDir, "slides")
	entries, err := os.ReadDir(slidesRoot)
	if err != nil {
		t.Skipf("no slides directory at %s: %v", slidesRoot, err)
	}
	parsed := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		raw, err := os.ReadFile(filepath.Join(slidesRoot, id, "manifest.json"))
		if err != nil {
			continue
		}
		slides, err := NormalizeSlidesJSON(raw)
		if err != nil {
			t.Errorf("%s: NormalizeSlidesJSON: %v", id, err)
			continue
		}
		if len(slides) == 0 {
			t.Errorf("%s: manifest produced no slides", id)
			continue
		}
		prevRound, prevSeq := 0, -1
		for i, slide := range slides {
			if slide.Round < 1 {
				t.Errorf("%s: slides[%d].round = %d, want 1-based", id, i, slide.Round)
			}
			if slide.Round < prevRound || (slide.Round == prevRound && slide.Seq < prevSeq) {
				t.Errorf("%s: slides not ordered at %d: %+v", id, i, slide)
			}
			prevRound, prevSeq = slide.Round, slide.Seq
			if slide.File == "" {
				t.Errorf("%s: slides[%d].file is empty", id, i)
			}
		}
		extras, err := LoadExtras(&library.LoadedReplay{
			ID:         id,
			Source:     library.SourceV2T,
			SlidesJSON: raw,
		}, nil, config.Paths{V2TLibraryDir: libDir})
		if err != nil {
			t.Errorf("%s: LoadExtras: %v", id, err)
			continue
		}
		wantDir := filepath.Join(slidesRoot, id)
		if filepath.Clean(extras.SlidesDir) != filepath.Clean(wantDir) {
			t.Errorf("%s: slidesDir = %q, want %q", id, extras.SlidesDir, wantDir)
		}
		if len(extras.Slides) != len(slides) {
			t.Errorf("%s: extras slides = %d, want %d", id, len(extras.Slides), len(slides))
		}
		imagePath := filepath.Join(extras.SlidesDir, slides[0].File)
		if info, err := os.Stat(imagePath); err != nil || info.IsDir() {
			t.Errorf("%s: first slide image %q missing: %v", id, imagePath, err)
		}
		parsed++
	}
	if parsed == 0 {
		t.Skip("no real slide manifests in the v2t library")
	}
}

// TestLoadExtrasWiring checks the bundle-derived fields and a fully synthetic
// companion pair, which covers the shapes not every real file carries (planted
// rounds, null sites, ...).
func TestLoadExtrasWiring(t *testing.T) {
	bundle := &Bundle{
		Rounds: []Round{
			{ResetMs: 0},
			{ResetMs: 90_000},
			{ResetMs: 150_000},
		},
		DefaultCustomNames: map[string]string{"v2t_101": "stax", "v2t_102": "iZu"},
	}
	loaded := &library.LoadedReplay{
		ID: "wiring",
		AnalyticsJSON: []byte(`{
			"map": "lotus",
			"nRounds": 1,
			"rounds": [{
				"roundNum": 1,
				"attackerTeam": "A",
				"buyTypeA": "full_buy",
				"buyTypeB": "eco",
				"keySwings": [
					{"t": 10000, "kind": "kill", "actorId": "12085", "team": "B", "deltaWinProb": 0.15, "description": "Izu eliminated Ash"}
				],
				"winProbTimeline": [
					{"t": 28600, "attackerWinProb": 0.5, "aliveAtk": 5, "aliveDef": 5, "planted": false, "teamAtkLoadout": 2200}
				],
				"classification": {
					"econMatchupAtk": "full_buy",
					"econMatchupDef": "eco",
					"atkFormation": "5-0-0",
					"defFormation": "2-1-2",
					"formationLanes": "A-B-C",
					"atkShape": "rush",
					"defShape": "unknown",
					"targetSite": "B",
					"plantSite": null,
					"stateText": "Map: lotus"
				}
			}]
		}`),
		TimingJSON: []byte(`{
			"video": "data/videos/x.mp4",
			"rounds": {
				"1": {"roundT0Sec": -23.1, "startSec": 0, "buyEndSec": 5.5, "endSec": 101, "plantSec": null},
				"2": {"roundT0Sec": 118.9, "startSec": 133, "buyEndSec": 147.5, "endSec": 187, "plantSec": 147.5}
			}
		}`),
	}

	extras, err := LoadExtras(loaded, bundle, config.Paths{})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	if len(extras.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", extras.Warnings)
	}
	if want := []int64{0, 90_000, 150_000}; !reflect.DeepEqual(extras.RoundTimeOffsets, want) {
		t.Errorf("roundTimeOffsets = %v, want %v", extras.RoundTimeOffsets, want)
	}
	if !reflect.DeepEqual(extras.DefaultCustomNames, bundle.DefaultCustomNames) {
		t.Errorf("defaultCustomNames = %v, want %v", extras.DefaultCustomNames, bundle.DefaultCustomNames)
	}

	round := extras.AnalyticsRound(1)
	if round == nil {
		t.Fatal("AnalyticsRound(1) = nil")
	}
	if round.AttackerTeam != "A" || round.BuyTypeA != "full_buy" || round.BuyTypeB != "eco" {
		t.Errorf("round summary = %+v", round)
	}
	if len(round.KeySwings) != 1 {
		t.Fatalf("keySwings = %+v, want 1", round.KeySwings)
	}
	swing := round.KeySwings[0]
	if swing.T != 10_000 || swing.Kind != "kill" || swing.ActorID != "12085" || swing.Team != "B" || swing.DeltaWinProb != 0.15 {
		t.Errorf("keySwings[0] = %+v, want all fields decoded", swing)
	}
	point := round.WinProbTimeline[0]
	if point.T != 28_600 || point.AttackerWinProb != 0.5 || point.AliveAtk != 5 || point.AliveDef != 5 || point.Planted {
		t.Errorf("winProbTimeline[0] = %+v", point)
	}
	if classification := round.Classification; classification == nil {
		t.Fatal("classification = nil")
	} else {
		if classification.FormationLanes != "A-B-C" || classification.AtkShape != "rush" || classification.DefShape != "unknown" {
			t.Errorf("classification = %+v", classification)
		}
		if classification.PlantSite != "" || classification.EconMatchupDef != "eco" {
			t.Errorf("classification = %+v, want null plantSite decoded as empty", classification)
		}
		if got, want := FormatFormationLegend(FormationMeta{
			FormationLanes: classification.FormationLanes,
			AtkShape:       classification.AtkShape,
			DefShape:       classification.DefShape,
		}), "隊形 = レーン別人数（A・B・C の順） · 攻め形: rush"; got != want {
			t.Errorf("FormatFormationLegend = %q, want %q", got, want)
		}
	}

	if extras.Timing == nil {
		t.Fatal("timing = nil")
	}
	if extras.Timing.Video != "data/videos/x.mp4" || len(extras.Timing.Rounds) != 2 {
		t.Errorf("timing = %+v", extras.Timing)
	}
	if first := extras.Timing.Rounds["1"]; first.StartSec != 0 || first.EndSec != 101 || first.PlantSec != nil {
		t.Errorf("timing rounds[1] = %+v", first)
	}
	if second := extras.Timing.Rounds["2"]; second.PlantSec == nil || *second.PlantSec != 147.5 {
		t.Errorf("timing rounds[2] = %+v, want plantSec 147.5", second)
	}
	if got := extras.LocalizedSwings(1); len(got) != 1 || got[0].Text != "Izu が Ash を倒した" {
		t.Errorf("LocalizedSwings(1) = %+v, want the localized kill", got)
	}

	// A nil bundle leaves the bundle-derived fields zero but still parses the
	// companions.
	extras, err = LoadExtras(&library.LoadedReplay{AnalyticsJSON: loaded.AnalyticsJSON}, nil, config.Paths{})
	if err != nil {
		t.Fatalf("LoadExtras(nil bundle): %v", err)
	}
	if extras.RoundTimeOffsets != nil || extras.DefaultCustomNames != nil {
		t.Errorf("nil bundle extras = %+v, want zero bundle fields", extras)
	}
	if extras.Analytics == nil {
		t.Error("nil bundle dropped the analytics companion")
	}
}

func TestLoadExtrasMalformedCompanions(t *testing.T) {
	if _, err := LoadExtras(nil, nil, config.Paths{}); err == nil {
		t.Fatal("LoadExtras(nil) error = nil, want an error")
	}

	t.Run("every malformed companion is skipped with a warning", func(t *testing.T) {
		loaded := &library.LoadedReplay{
			AnalyticsJSON: []byte(`{"rounds":`),
			TimingJSON:    []byte(`{"rounds":5}`),
			SlidesJSON:    []byte(`not json`),
		}
		extras, err := LoadExtras(loaded, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras: %v", err)
		}
		if extras.Analytics != nil || extras.Timing != nil || extras.Slides != nil {
			t.Errorf("extras = %+v, want nil companions", extras)
		}
		if len(extras.Warnings) != 3 {
			t.Fatalf("warnings = %v, want 3", extras.Warnings)
		}
		joined := strings.Join(extras.Warnings, "\n")
		for _, prefix := range []string{"analytics: ", "timing: ", "slides: "} {
			if !strings.Contains(joined, prefix) {
				t.Errorf("warnings = %v, want a %q entry", extras.Warnings, prefix)
			}
		}
	})

	t.Run("a malformed companion does not drop a valid sibling", func(t *testing.T) {
		loaded := &library.LoadedReplay{
			AnalyticsJSON: []byte(`{"map":"lotus","nRounds":1,"rounds":[]}`),
			TimingJSON:    []byte(`[1,2]`),
		}
		extras, err := LoadExtras(loaded, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras: %v", err)
		}
		if extras.Analytics == nil || extras.Analytics.Map != "lotus" {
			t.Errorf("analytics = %+v, want the valid sibling", extras.Analytics)
		}
		if extras.Timing != nil {
			t.Errorf("timing = %+v, want nil", extras.Timing)
		}
		if len(extras.Warnings) != 1 || !strings.Contains(extras.Warnings[0], "timing: ") {
			t.Errorf("warnings = %v, want one timing warning", extras.Warnings)
		}
	})

	t.Run("an unrecognized slides manifest shape warns", func(t *testing.T) {
		extras, err := LoadExtras(&library.LoadedReplay{SlidesJSON: []byte(`{"foo":1}`)}, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras: %v", err)
		}
		if extras.Slides != nil {
			t.Errorf("slides = %+v, want nil", extras.Slides)
		}
		if len(extras.Warnings) != 1 || !strings.Contains(extras.Warnings[0], "slides: ") {
			t.Errorf("warnings = %v, want one slides warning", extras.Warnings)
		}
	})

	t.Run("null and blank companions count as absent", func(t *testing.T) {
		loaded := &library.LoadedReplay{
			AnalyticsJSON: []byte(`null`),
			TimingJSON:    []byte("  \n"),
			SlidesJSON:    []byte(` null `),
		}
		extras, err := LoadExtras(loaded, nil, config.Paths{})
		if err != nil {
			t.Fatalf("LoadExtras: %v", err)
		}
		if extras.Analytics != nil || extras.Timing != nil || extras.Slides != nil {
			t.Errorf("extras = %+v, want nil companions", extras)
		}
		if len(extras.Warnings) != 0 {
			t.Errorf("warnings = %v, want none for absent companions", extras.Warnings)
		}
	})
}

func TestLoadExtrasSlidesDir(t *testing.T) {
	tmp := t.TempDir()
	// Existing slides directory resolves.
	if err := os.MkdirAll(filepath.Join(tmp, "slides", "abc123"), 0o755); err != nil {
		t.Fatal(err)
	}
	extras, err := LoadExtras(&library.LoadedReplay{ID: "abc123", Source: library.SourceV2T}, nil, config.Paths{V2TLibraryDir: tmp})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	want := filepath.Join(tmp, "slides", "abc123")
	if filepath.Clean(extras.SlidesDir) != filepath.Clean(want) {
		t.Errorf("slidesDir = %q, want %q", extras.SlidesDir, want)
	}

	// The bundle's replay id is the fallback when the loaded replay has none.
	extras, err = LoadExtras(&library.LoadedReplay{}, &Bundle{ReplayID: "abc123"}, config.Paths{V2TLibraryDir: tmp})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	if filepath.Clean(extras.SlidesDir) != filepath.Clean(want) {
		t.Errorf("bundle-id slidesDir = %q, want %q", extras.SlidesDir, want)
	}

	cases := []struct {
		name   string
		loaded *library.LoadedReplay
		paths  config.Paths
	}{
		{
			name:   "missing slides directory",
			loaded: &library.LoadedReplay{ID: "nope"},
			paths:  config.Paths{V2TLibraryDir: tmp},
		},
		{
			name:   "no v2t library configured",
			loaded: &library.LoadedReplay{ID: "abc123"},
			paths:  config.Paths{},
		},
		{
			name:   "unsafe replay id",
			loaded: &library.LoadedReplay{ID: ".."},
			paths:  config.Paths{V2TLibraryDir: tmp},
		},
		{
			name:   "no replay id at all",
			loaded: &library.LoadedReplay{},
			paths:  config.Paths{V2TLibraryDir: tmp},
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			extras, err := LoadExtras(tt.loaded, nil, tt.paths)
			if err != nil {
				t.Fatalf("LoadExtras: %v", err)
			}
			if extras.SlidesDir != "" {
				t.Errorf("slidesDir = %q, want empty", extras.SlidesDir)
			}
		})
	}

	// A file where the slides directory should be does not count as a directory.
	if err := os.WriteFile(filepath.Join(tmp, "slides", "def456"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	extras, err = LoadExtras(&library.LoadedReplay{ID: "def456"}, nil, config.Paths{V2TLibraryDir: tmp})
	if err != nil {
		t.Fatalf("LoadExtras: %v", err)
	}
	if extras.SlidesDir != "" {
		t.Errorf("slidesDir = %q, want empty for a non-directory", extras.SlidesDir)
	}
}

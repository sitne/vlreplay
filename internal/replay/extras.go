package replay

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

// Extras holds the optional coaching companions that a replay may carry next
// to its main JSON payload, mirroring CoachingExtras in src/types/replay.ts.
//
// The WebView app fetches the companions from the library endpoint and passes
// them to the drawer untouched; here they are parsed once into Go types so the
// native coaching drawer can render them without touching JSON again. Every
// field is optional: a replay without companions yields a zero Extras, and a
// malformed companion only nils out that companion (see LoadExtras).
type Extras struct {
	Analytics *AnalyticsDocument `json:"analytics,omitempty"`
	Timing    *TimingDocument    `json:"timing,omitempty"`
	Slides    []SlideEntry       `json:"slides,omitempty"`
	// SlidesDir is the filesystem directory the SlideEntry.File names are
	// relative to, or "" when it could not be resolved.
	SlidesDir string `json:"slidesDir,omitempty"`
	// RoundTimeOffsets is the global start of each bundle round in order:
	// RoundTimeOffsets[i] == bundle.Rounds[i].ResetMs. Add it to a round-local
	// millisecond value (a slide's tMs or an analytics swing/win-prob t) to
	// land on the global replay timeline, as roundTimeOffsets does in the
	// WebView.
	RoundTimeOffsets []int64 `json:"roundTimeOffsets,omitempty"`
	// DefaultCustomNames comes from the bundle: it maps v2t player subjects
	// ("v2t_<actorId>") to the roster names. It is the same map, not a copy.
	DefaultCustomNames map[string]string `json:"defaultCustomNames,omitempty"`
	// Warnings records companions that were present but could not be parsed.
	// LoadExtras still returns the remaining companions; this list makes the
	// skipped ones visible to the caller.
	Warnings []string `json:"warnings,omitempty"`
}

// AnalyticsDocument mirrors V2tAnalyticsDocument in src/types/replay.ts: the
// per-round coaching analytics produced by v2t's analytics pipeline. Fields the
// drawer does not read (zones, teams, players and the per-round kill/utility
// detail) are intentionally not decoded.
type AnalyticsDocument struct {
	Map             string            `json:"map"`
	NRounds         int               `json:"nRounds"`
	Rounds          []AnalyticsRound  `json:"rounds"`
	PlaybookSummary []PlaybookSummary `json:"playbookSummary,omitempty"`
	Teams           json.RawMessage   `json:"teams,omitempty"`
	Players         json.RawMessage   `json:"players,omitempty"`
	Zones           json.RawMessage   `json:"zones,omitempty"`
}

// AnalyticsRound mirrors V2tAnalyticsRound in src/types/replay.ts.
type AnalyticsRound struct {
	// RoundNum is the 1-based round number the analytics producer uses; it is
	// the key Extras.AnalyticsRound takes.
	RoundNum        int             `json:"roundNum"`
	AttackerTeam    string          `json:"attackerTeam,omitempty"`
	BuyTypeA        string          `json:"buyTypeA,omitempty"`
	BuyTypeB        string          `json:"buyTypeB,omitempty"`
	WinProbTimeline []WinProbPoint  `json:"winProbTimeline,omitempty"`
	KeySwings       []KeySwing      `json:"keySwings,omitempty"`
	Classification  *Classification `json:"classification,omitempty"`
	Rotations       json.RawMessage `json:"rotations,omitempty"`
	OpeningShapes   json.RawMessage `json:"openingShapes,omitempty"`
	Utilities       json.RawMessage `json:"utilities,omitempty"`
	Kills           json.RawMessage `json:"kills,omitempty"`
	Tradeability    json.RawMessage `json:"tradeability,omitempty"`
	Decisions       json.RawMessage `json:"decisions,omitempty"`
	FeatureVector   []float64       `json:"featureVector,omitempty"`
}

// WinProbPoint is one sample of the attacker win-probability timeline. T is in
// round-local milliseconds: v2t restarts it at the round's freezetime end
// (28.6 s in its generated data), so add Extras.RoundTimeOffsets to reach the
// global replay timeline. Extra loadout fields the producer also writes are
// ignored.
type WinProbPoint struct {
	T               int64   `json:"t"`
	AttackerWinProb float64 `json:"attackerWinProb"`
	AliveAtk        int     `json:"aliveAtk"`
	AliveDef        int     `json:"aliveDef"`
	Planted         bool    `json:"planted"`
}

// KeySwing is one swing event the analytics pipeline flagged, with the English
// description LocalizeSwingDescription translates. T is round-local
// milliseconds, like WinProbPoint.T.
type KeySwing struct {
	T            int64   `json:"t"`
	Kind         string  `json:"kind,omitempty"`
	ActorID      string  `json:"actorId,omitempty"`
	Team         string  `json:"team,omitempty"`
	DeltaWinProb float64 `json:"deltaWinProb"`
	Description  string  `json:"description"`
}

// Classification mirrors the classification block of V2tAnalyticsRound in
// src/types/replay.ts: economy matchup, att/def formation, shape tags and the
// producer's state summary.
type Classification struct {
	EconMatchupAtk string `json:"econMatchupAtk,omitempty"`
	EconMatchupDef string `json:"econMatchupDef,omitempty"`
	AtkFormation   string `json:"atkFormation,omitempty"`
	DefFormation   string `json:"defFormation,omitempty"`
	FormationLanes string `json:"formationLanes,omitempty"`
	AtkShape       string `json:"atkShape,omitempty"`
	DefShape       string `json:"defShape,omitempty"`
	TargetSite     string `json:"targetSite,omitempty"`
	PlantSite      string `json:"plantSite,omitempty"`
	StateText      string `json:"stateText,omitempty"`
}

// PlaybookSummary is one aggregated playbook row of the analytics document
// (team/side/economy/formation grouping with its round list and win rate).
type PlaybookSummary struct {
	Team        string  `json:"team"`
	Side        string  `json:"side"`
	EconMatchup string  `json:"econMatchup"`
	Formation   string  `json:"formation"`
	PrimaryTag  string  `json:"primaryTag"`
	Rounds      []int   `json:"rounds"`
	Wins        int     `json:"wins"`
	Count       int     `json:"count"`
	WinRate     float64 `json:"winRate"`
}

// TimingDocument mirrors V2tTimingDocument in src/types/replay.ts: the VOD
// video's per-round timing, keyed by the 1-based round number as a string. All
// times are seconds into the video.
type TimingDocument struct {
	Video     string                 `json:"video,omitempty"`
	Rounds    map[string]TimingRound `json:"rounds,omitempty"`
	Segments  json.RawMessage        `json:"segments,omitempty"`
	Transform json.RawMessage        `json:"transform,omitempty"`
}

// TimingRound is one round's VOD segment in seconds.
type TimingRound struct {
	RoundT0Sec float64  `json:"roundT0Sec"`
	StartSec   float64  `json:"startSec"`
	BuyEndSec  float64  `json:"buyEndSec"`
	EndSec     float64  `json:"endSec"`
	PlantSec   *float64 `json:"plantSec,omitempty"`
}

// SlideEntry mirrors the normalized V2tSlideEntry in src/types/replay.ts.
//
// The producers ship three manifest shapes (a flat array, {slides: [...]}, and
// v2t's {rounds: {"1": [...]}}); NormalizeSlidesJSON flattens all of them into
// this shape, mapping filename/title to File/Label and 1-based round keys to
// Round. Seq is always filled (defaulting to the entry's position) so callers
// can order entries without re-deriving it.
type SlideEntry struct {
	Round int    `json:"round"`
	Seq   int    `json:"seq"`
	TMs   *int64 `json:"tMs,omitempty"`
	Kind  string `json:"kind,omitempty"`
	File  string `json:"file,omitempty"`
	Path  string `json:"path,omitempty"`
	Label string `json:"label,omitempty"`
}

// LoadExtras parses a loaded replay's optional companion JSON into Extras and
// wires the per-round timeline offsets and roster names from bundle.
//
// Malformed companions are deliberately not fatal: a companion that is present
// but cannot be decoded leaves its Extras field nil and appends a message to
// Extras.Warnings, while the remaining companions are still parsed. The error
// return therefore only reports a caller bug (a nil loaded replay); a replay
// with corrupt companions still loads, exactly as the WebView keeps showing a
// replay whose analytics JSON failed to parse. bundle may be nil, in which case
// the bundle-derived fields are left zero.
func LoadExtras(loaded *library.LoadedReplay, bundle *Bundle, paths config.Paths) (*Extras, error) {
	if loaded == nil {
		return nil, errors.New("load extras: nil loaded replay")
	}

	extras := &Extras{}
	if bundle != nil {
		extras.DefaultCustomNames = bundle.DefaultCustomNames
		extras.RoundTimeOffsets = make([]int64, 0, len(bundle.Rounds))
		for i := range bundle.Rounds {
			extras.RoundTimeOffsets = append(extras.RoundTimeOffsets, bundle.Rounds[i].ResetMs)
		}
	}

	if presentJSON(loaded.AnalyticsJSON) {
		var doc AnalyticsDocument
		if err := json.Unmarshal(loaded.AnalyticsJSON, &doc); err != nil {
			extras.warn("analytics", err)
		} else if doc.Map == "" && len(doc.Rounds) == 0 {
			// Valid JSON, but nothing the drawer can draw: the keys were
			// renamed or the pipeline wrote an empty document.
			extras.warn("analytics", errors.New("document has neither a map nor rounds"))
		} else {
			extras.Analytics = &doc
		}
	}

	if presentJSON(loaded.TimingJSON) {
		var doc TimingDocument
		if err := json.Unmarshal(loaded.TimingJSON, &doc); err != nil {
			extras.warn("timing", err)
		} else if doc.Video == "" && len(doc.Rounds) == 0 {
			extras.warn("timing", errors.New("document has neither a video nor rounds"))
		} else {
			extras.Timing = &doc
		}
	}

	if presentJSON(loaded.SlidesJSON) {
		slides, err := NormalizeSlidesJSON(loaded.SlidesJSON)
		switch {
		case err != nil:
			extras.warn("slides", err)
		case slides == nil:
			extras.warn("slides", errors.New("unrecognized manifest shape"))
		case len(slides) == 0:
			extras.warn("slides", errors.New("manifest has no entries"))
		default:
			extras.Slides = slides
		}
	}

	extras.SlidesDir = resolveSlidesDir(loaded, bundle, paths)
	if len(extras.Slides) > 0 && extras.SlidesDir == "" {
		extras.warn("slides", errors.New("slide directory could not be resolved, so slide images will not load"))
	}
	return extras, nil
}

// warn records a skipped companion in Extras.Warnings.
func (e *Extras) warn(companion string, err error) {
	e.Warnings = append(e.Warnings, companion+": "+err.Error())
}

// AnalyticsRound returns the analytics of the given 1-based analytics round
// number (AnalyticsRound.RoundNum, as the WebView's roundNum1 lookup), or nil
// when the round or the whole analytics companion is missing.
func (e *Extras) AnalyticsRound(roundNum int) *AnalyticsRound {
	if e == nil || e.Analytics == nil {
		return nil
	}
	for i := range e.Analytics.Rounds {
		if e.Analytics.Rounds[i].RoundNum == roundNum {
			return &e.Analytics.Rounds[i]
		}
	}
	return nil
}

// presentJSON reports whether raw holds an actual JSON value: empty input and a
// bare null both count as "absent", as loaded.analyticsJson ?? null does in the
// WebView loader.
func presentJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// resolveSlidesDir resolves the directory v2t keeps a replay's slide images
// in: <V2TLibraryDir>/slides/<replayID>. It returns "" when no v2t library is
// configured, the replay id is missing or unsafe, or that directory does not
// exist. The replay id is validated with library.ValidateID before it is joined
// onto the library path so a hostile id cannot escape it.
func resolveSlidesDir(loaded *library.LoadedReplay, bundle *Bundle, paths config.Paths) string {
	if paths.V2TLibraryDir == "" {
		return ""
	}
	id := loaded.ID
	if id == "" && bundle != nil {
		id = bundle.ReplayID
	}
	if id == "" || library.ValidateID(id) != nil {
		return ""
	}
	dir := filepath.Join(paths.V2TLibraryDir, "slides", id)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// NormalizeSlidesJSON normalizes the slide manifest shapes v2t and vlrr produce
// into a flat, ordered []SlideEntry, porting normalizeSlidesJson in
// src/lib/slides.ts:
//
//   - a flat []SlideEntry document,
//   - {"slides": [...]},
//   - v2t's generated {"rounds": {"1": [{filename, title, tMs, ...}], "2": [...]}},
//     whose 1-based round keys become SlideEntry.Round and whose filename/title
//     become File/Label.
//
// Unrecognized JSON shapes return (nil, nil), matching the null slides.ts
// reports; an error means raw was not valid JSON at all.
func NormalizeSlidesJSON(raw []byte) ([]SlideEntry, error) {
	if !presentJSON(raw) {
		return nil, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("decode slides manifest: %w", err)
	}
	return normalizeSlidesValue(value), nil
}

// normalizeSlidesValue implements the shape dispatch of normalizeSlidesJson.
func normalizeSlidesValue(value any) []SlideEntry {
	switch v := value.(type) {
	case []any:
		// A flat manifest enumerates the entries the filter left behind, as
		// raw.filter(isRecord).map((entry, idx) => ...) does.
		return slidesFromRecords(recordItems(v), nil)
	case map[string]any:
		if list, ok := v["slides"].([]any); ok {
			return slidesFromRecords(recordItems(list), nil)
		}
		rounds, ok := v["rounds"].(map[string]any)
		if !ok {
			return nil
		}
		out := make([]SlideEntry, 0)
		for key, entries := range rounds {
			list, ok := entries.([]any)
			if !ok {
				continue
			}
			// v2t keys rounds 1-based; non-numeric keys fall back to round 1,
			// like Number(key) === NaN does in slides.ts.
			roundFromKey := parseRoundKey(key)
			for idx, item := range list {
				rec, ok := item.(map[string]any)
				if !ok {
					continue
				}
				out = append(out, slideFromRecord(rec, idx, roundFromKey))
			}
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Round != out[j].Round {
				return out[i].Round < out[j].Round
			}
			return out[i].Seq < out[j].Seq
		})
		return out
	default:
		return nil
	}
}

// recordItems keeps only the object elements of a JSON array.
func recordItems(list []any) []map[string]any {
	records := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if rec, ok := item.(map[string]any); ok {
			records = append(records, rec)
		}
	}
	return records
}

// slidesFromRecords maps object entries to SlideEntry values, numbering gaps
// with their position, as entryToSlide(entry, idx, undefined) does.
func slidesFromRecords(records []map[string]any, roundFromKey *int) []SlideEntry {
	out := make([]SlideEntry, 0, len(records))
	for idx, rec := range records {
		out = append(out, slideFromRecord(rec, idx, roundFromKey))
	}
	return out
}

// slideFromRecord ports entryToSlide: explicit round/seq win, then the round
// from the manifest key (for v2t's rounds map), then the defaults of round 1 and
// the entry's position. file/label accept the producer aliases.
func slideFromRecord(rec map[string]any, idx int, roundFromKey *int) SlideEntry {
	entry := SlideEntry{Round: 1, Seq: idx}
	if round := firstInt(rec, "round", "roundNum"); round != nil {
		entry.Round = *round
	} else if roundFromKey != nil {
		entry.Round = *roundFromKey
	}
	if seq := firstInt(rec, "seq", "index"); seq != nil {
		entry.Seq = *seq
	}
	if tMs, ok := firstNumber(rec, "tMs"); ok {
		ms := int64(tMs)
		entry.TMs = &ms
	}
	entry.Kind = firstString(rec, "kind")
	entry.File = firstString(rec, "file", "filename", "path")
	entry.Path = firstString(rec, "path")
	entry.Label = firstString(rec, "label", "title")
	return entry
}

// parseRoundKey parses a v2t manifest round key ("1", "2", ...). It returns nil
// for keys JavaScript's Number(key) would call non-finite, so the entry falls
// back to round 1.
func parseRoundKey(key string) *int {
	value, err := strconv.ParseFloat(strings.TrimSpace(key), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	round := int(value)
	return &round
}

// firstNumber returns the first finite number among keys, as num() does for the
// slide manifest aliases.
func firstNumber(rec map[string]any, keys ...string) (float64, bool) {
	for _, key := range keys {
		if value, ok := numberValue(rec[key]); ok {
			return value, true
		}
	}
	return 0, false
}

// firstInt is firstNumber truncated to an int; nil when no key holds a number.
func firstInt(rec map[string]any, keys ...string) *int {
	value, ok := firstNumber(rec, keys...)
	if !ok {
		return nil
	}
	n := int(value)
	return &n
}

// numberValue converts a decoded JSON number, rejecting non-finite ones like
// num() in slides.ts.
func numberValue(value any) (float64, bool) {
	number, ok := value.(float64)
	if !ok || math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}
	return number, true
}

// firstString returns the first non-blank string among keys, preserving its
// whitespace like str() in slides.ts (which only rejects blank strings).
func firstString(rec map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := rec[key].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

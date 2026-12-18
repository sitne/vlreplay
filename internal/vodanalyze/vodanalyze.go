// Package vodanalyze turns a range of a VOD into a tracked list of minimap
// player positions.
//
// The package is the first step of the VOD pipeline: it extracts frames with
// internal/vod, aligns the minimap, and tracks a short ID per detected agent.
// It also samples the broadcast Side-HUD, kill feed, spike sightings and
// smokes. It stops before round segmentation and ReplayDocument conversion.
//
// The two expensive/networked pieces are interfaces:
//
//   - FrameSource supplies decoded frames. The default implementation runs
//     vod.EnsureTools and vod.ExtractFrames; tests can inject a synthetic
//     source and never touch the network.
//   - minimap.Detector finds markers in one frame. The default is
//     minimap.ClassicalDetector; an ONNX model under the data directory wins.
//
// Alignment happens once, on the first frame that aligns: a broadcast keeps the
// minimap slot fixed, and minimap.ClassicalDetector is built for one Transform,
// so re-aligning would produce ROIs that disagree with its ring and map mask.
// Leading frames whose alignment fails or scores below Options.MinAlignScore are
// skipped instead of failing the analysis: a VLR.gg clip starts on the
// broadcast's fly-through with no HUD. The adopted transform is recorded on the
// Analysis so later stages can reproduce the pixel-to-map conversion.
package vodanalyze

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/infer"
	"github.com/sitne/vlreplay/internal/minimap"
	"github.com/sitne/vlreplay/internal/replay"
	"github.com/sitne/vlreplay/internal/vod"
)

// Sampling and tracking defaults.
const (
	// MinFPS and MaxFPS bound the frame sampling rate accepted by Analyze.
	MinFPS = vod.MinFPS
	// MaxFPS is the upper sampling bound.
	MaxFPS = vod.MaxFPS
	// DefaultFPS is used when Options.FPS is zero, negative, or not finite.
	DefaultFPS = 2.0
	// MaxRangeSeconds caps one analyzed window. It matches the frame
	// extractor's limit.
	MaxRangeSeconds = vod.MaxRangeSeconds

	// DefaultMaxAgeMs is how long a track survives without a detection: five seconds, ten frames at 2 fps.
	DefaultMaxAgeMs int64 = 5000
	// DefaultMaxIDs bounds the number of track IDs one analysis may issue.
	// Retired IDs are reused (by agent once the retirement is old), and once the
	// budget is spent the oldest ID of the role is recycled instead of dropping
	// markers. A noisy 1 fps broadcast can otherwise spend thousands of tracks.
	DefaultMaxIDs = 256
	// DefaultMaxRoster is the number of tracked players Analyze keeps in its
	// output: five attack and five defense markers, the VALORANT roster size.
	// A detector working on a noisy broadcast can identify more IDs over a
	// long window; vodreplay allocates one bundle slot per ID, so the analysis
	// merges the IDs that can only be one player (same role and agent,
	// non-overlapping in time), keeps the players covering the most of the
	// window, and trims the rest to the roster before handing it on.
	DefaultMaxRoster = replay.RosterSize
	// DefaultMinAlignScore is the lowest minimap alignment score Analyze
	// accepts. A lower score fails the analysis instead of silently emitting
	// empty frames.
	DefaultMinAlignScore = 0.30
	// DefaultAlignSkipMs is how long Analyze may spend skipping leading frames
	// while the minimap alignment keeps failing or scoring below MinAlignScore.
	// A VLR.gg ?t= timestamp typically starts 20–30 s before the round and the
	// broadcast is still flying over the map; a match's first map can also open
	// with a longer pre-game segment, so the window is five minutes. After the
	// first 30 s frames are probed only every couple of seconds so a
	// non-gameplay VOD does not stall the analysis.
	DefaultAlignSkipMs int64 = 300_000
	// alignDenseWindowMs is the opening part of the alignment window that
	// probes every sampled frame; after it the search drops to a sparse cadence.
	alignDenseWindowMs int64 = 30_000
	// DefaultAcceptAlignScore is the alignment score that ends the leading-frame
	// search immediately: a transform this good is unlikely to be improved on by
	// a later frame. It matches v2t's minimap accept_score.
	DefaultAcceptAlignScore = 0.42
	fallbackUVPerCm         = 8e-5
)

// Errors callers can match with errors.Is.
var (
	// ErrInvalidMap reports a missing map name. The name is part of the output
	// contract even when the caller injects its own detector.
	ErrInvalidMap = errors.New("vodanalyze: map name is required")
	// ErrInvalidRange reports a negative, empty, or non-finite range.
	ErrInvalidRange = errors.New("vodanalyze: invalid time range")
	// ErrRangeTooLong reports a range longer than MaxRangeSeconds.
	ErrRangeTooLong = errors.New("vodanalyze: range is longer than 75 minutes")
	// ErrMissingURL reports that the default frame source has no VOD URL.
	ErrMissingURL = errors.New("vodanalyze: VOD URL is required when no FrameSource is supplied")
	// ErrNoFrames reports that the frame source produced no frames at all.
	ErrNoFrames = errors.New("vodanalyze: source produced no frames")
	// ErrEmptyFrame reports a frame with a nil or zero-sized image.
	ErrEmptyFrame = errors.New("vodanalyze: frame is empty")
	// ErrNoMapImage reports that the default detector cannot align the
	// minimap because no map texture was supplied.
	ErrNoMapImage = errors.New("vodanalyze: map image is required to align the minimap")
	// ErrNoAgentIcons reports that the default detector has no way to resolve
	// agent icons.
	ErrNoAgentIcons = errors.New("vodanalyze: agent icons or an asset store are required for the default detector")
	// ErrNoAgents reports that the default detector was given no agents.
	ErrNoAgents = errors.New("vodanalyze: at least one attack or defense agent is required for the default detector")
	// ErrMissingTransform reports that an injected detector was not paired
	// with the minimap transform its candidate pixels belong to.
	ErrMissingTransform = errors.New("vodanalyze: a positive Transform is required when a Detector is injected")
	// ErrAlignment reports a minimap alignment that failed or scored below
	// Options.MinAlignScore.
	ErrAlignment = errors.New("vodanalyze: minimap alignment failed")
	// ErrInvalidTracking reports out-of-range TrackingOptions.
	ErrInvalidTracking = errors.New("vodanalyze: invalid tracking options")
)

// Transform is the minimap slot an Analysis used, in frame pixels. It mirrors
// minimap.Transform but keeps a stable JSON contract for consumers that do not
// import the detector package.
type Transform struct {
	// RotK is the clockwise rotation in quarter turns (0..3).
	RotK int `json:"rotK"`
	// X0 and Y0 are the top-left of the minimap square in frame pixels.
	X0 int `json:"x0"`
	Y0 int `json:"y0"`
	// Size is the minimap edge length in pixels.
	Size int `json:"size"`
	// Score is the alignment NCC score.
	Score float64 `json:"score"`
}

// TrackedAgent is one detected and tracked player in one frame.
type TrackedAgent struct {
	// ID is the short track ID (a1, a2, ...). It survives frames without a
	// detection for Tracking.MaxAge frames.
	ID string `json:"id"`
	// Agent is the detected agent slug, or "" when no label was confirmed.
	Agent string `json:"agent"`
	// Role is the marker ring role ("atk" or "def").
	Role string `json:"role"`
	// X and Y are the marker centre in normalised map coordinates (0..1),
	// rounded to 4 decimal places.
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Score is the detector's agent NCC score, rounded to 4 decimal places.
	Score    float64 `json:"score"`
	ViewDX   float64 `json:"viewDx,omitempty"`
	ViewDY   float64 `json:"viewDy,omitempty"`
	ViewConf float64 `json:"viewConf,omitempty"`
}

// Frame is one analyzed frame.
type Frame struct {
	// TMs is the frame time in milliseconds, relative to the start of the
	// analyzed range.
	TMs int64 `json:"tMs"`
	// Agents are the tracks observed in this frame, ordered by track creation.
	Agents []TrackedAgent `json:"agents"`
}

// Analysis is the JSON document Analyze produces.
type Analysis struct {
	MapName string  `json:"mapName"`
	FPS     float64 `json:"fps"`
	// Transform is the minimap slot the pixels were mapped with.
	Transform Transform `json:"transform"`
	Frames    []Frame   `json:"frames"`
	// RosterStats reports what the roster bound did, when it changed the
	// frames. It is nil when the bound kept every observed player in place.
	RosterStats *RosterStats `json:"rosterStats,omitempty"`
	// Warnings reports recoverable analysis anomalies: roster observations the
	// bound could not place, and impossible agent labels it had to reassign.
	Warnings []string `json:"warnings,omitempty"`

	DetectorBackend        string  `json:"detectorBackend,omitempty"`
	MeanDetectionsPerFrame float64 `json:"meanDetectionsPerFrame,omitempty"`
	FixedSlots             bool    `json:"-"`
	// Profiles is the per-template score evidence the label repair needs when
	// a caller merges analyses. It is not part of the document.
	Profiles AgentProfiles `json:"-"`
	// MapAsset is the map scale roster consolidation needs.
	MapAsset           *assets.MapAsset      `json:"-"`
	SideHUD            []SideHUDFrame        `json:"-"`
	SideHUDAgents      [10]string            `json:"-"`
	KillFeed           []KillFeedObservation `json:"-"`
	SpikeSamples       []SpikeSample         `json:"-"`
	Smokes             []MinimapSmoke        `json:"-"`
	Utilities          []ClusteredUtility    `json:"-"`
	AbilityChargeDrops []AbilityChargeDrop   `json:"-"`
	RealignCount       int                   `json:"realignCount,omitempty"`
	NonLiveFrames      int                   `json:"nonLiveFrames,omitempty"`
}

// RosterStats is the roster bound's report: how many track IDs the analysis
// produced, how many players the bound kept, and what happened to the
// observations of the IDs that were not kept.
type RosterStats struct {
	// TrackIDs is the number of distinct track IDs before the bound.
	TrackIDs int `json:"trackIds"`
	// KeptPlayers is the number of players the bound kept.
	KeptPlayers int `json:"keptPlayers"`
	// RemappedObservations counts observations of unselected IDs that were
	// attributed to the nearest kept same-role player.
	RemappedObservations int `json:"remappedObservations"`
	// DroppedObservations counts observations left with no kept same-role
	// player close enough in space: these are the detections the bound removed.
	DroppedObservations int `json:"droppedObservations"`
}

// SourceFrame is one decoded frame supplied by a FrameSource.
type SourceFrame struct {
	// TMs is the frame time in milliseconds. The default source reports time
	// relative to the start of the analyzed range.
	TMs int64
	// Image is the full decoded frame. It is only valid until the yield
	// callback returns.
	Image image.Image
}

// FrameSource supplies decoded frames in playback order.
//
// Frames calls yield once per frame. It must stop and return yield's error when
// yield fails, and must return ctx.Err() when ctx is done. A source that yields
// nothing makes Analyze return ErrNoFrames.
type FrameSource interface {
	Frames(ctx context.Context, yield func(SourceFrame) error) error
}

// TrackingOptions tunes nearest-neighbour association.
type TrackingOptions struct {
	// MaxAge is how many consecutive frames a track may miss before its ID is
	// retired. Zero selects ceil(DefaultMaxAgeMs*Options.FPS/1000) frames;
	// negative values are an error.
	MaxAge int
	// MaxDistanceFraction overrides the association gate with a fraction of
	// the minimap edge at the 2 fps reference rate. Zero keeps the physical
	// default gate; values outside (0, 1] are an error.
	MaxDistanceFraction float64
	// MaxIDs bounds the number of IDs the tracker issues over one analysis.
	// Zero selects DefaultMaxIDs; negative values are an error. Retired IDs are
	// reused, and once the budget is spent the oldest same-role ID is recycled
	// before a nearby track is used or the candidate dropped and counted.
	MaxIDs int
}

// Options describes one analysis.
type Options struct {
	// URL is the VOD page URL. It is required when Source is nil and is
	// validated by internal/vod (YouTube or Twitch http(s) only).
	URL string
	// StartSec and EndSec select the range. EndSec must be greater than
	// StartSec and the window may not exceed MaxRangeSeconds.
	StartSec float64
	EndSec   float64
	// FPS is the sampling rate, clamped to [MinFPS, MaxFPS]. Zero, negative,
	// NaN and infinite values select DefaultFPS (2).
	FPS float64
	// DataDir is where internal/vod installs yt-dlp and ffmpeg on first use.
	// It is only used by the default frame source.
	DataDir string
	// OutDir receives the extracted frames. Empty means a temporary directory
	// that is removed when the source finishes; a caller-supplied directory is
	// left in place.
	OutDir string
	// MapName is the map slug recorded in the Analysis (for example
	// "ascent"). It also selects the map texture when Store is used.
	MapName string

	// Source replaces internal/vod. When set, no tool is resolved and no
	// network access happens.
	Source FrameSource
	// Detector replaces the default ClassicalDetector. When set, Transform is
	// required and alignment is skipped: the caller already knows the minimap
	// slot the detector works in.
	Detector minimap.Detector
	// Transform is the minimap slot associated with Detector. It is ignored
	// when Detector is nil (Analyze aligns the first frame instead).
	Transform minimap.Transform
	// Pad is the extra pixels around the minimap passed to an injected
	// detector as its ROI. The default ClassicalDetector uses its own default
	// padding instead.
	Pad int

	// Store resolves the map texture and agent icons for the default detector.
	Store *assets.Store
	// MapAsset is the map's world-to-minimap transform, the scale the cm-based
	// gates use. Nil resolves it from Store by MapName.
	MapAsset *assets.MapAsset
	// MapImage is the minimap texture, overriding Store. It is required for
	// alignment when Detector is nil.
	MapImage image.Image
	// AgentIcons maps agent slug to a decoded portrait, overriding Store.
	AgentIcons map[string]image.Image
	// Background is the optional static background used by the classical
	// detector's foreground gate.
	Background image.Image
	// AttackAgents and DefenseAgents list the agents whose markers the default
	// detector looks for.
	AttackAgents       []string
	DefenseAgents      []string
	TeamAAgents        []string
	TeamBAgents        []string
	TeamAFirstHalfSide string

	// AlignOptions scopes the one-shot minimap alignment.
	AlignOptions minimap.AlignOptions
	// MinAlignScore is the lowest accepted alignment score. Zero selects
	// DefaultMinAlignScore.
	MinAlignScore float64
	// AlignSkipFrames is how many leading frames may be skipped while the
	// minimap alignment fails or scores below MinAlignScore. The first frame
	// that aligns at or above DefaultAcceptAlignScore starts the analysis
	// immediately; otherwise the best-scoring frame of the skipped window is
	// adopted. Zero selects 30 seconds worth of frames at Options.FPS, and a
	// negative value disables the skip so the first frame must align.
	AlignSkipFrames int

	// Tracking tunes association.
	Tracking TrackingOptions
	// MaxRoster bounds the active roster in the Analysis: the attack and defense
	// players covering the most of the window are kept, at most half the bound
	// each (an odd bound gives the extra slot to attack). IDs that can only be
	// the same player are merged first: same role and agent, non-overlapping in
	// time, with at most a short gap between them. Observations of players
	// outside the bound are remapped onto the nearest kept player of the same
	// role, and RosterStats reports what could not be placed. Zero selects
	// DefaultMaxRoster (10); a negative value disables the bound.
	MaxRoster int

	// DeferRosterTrim skips the window roster bound and label rebalance so a
	// caller can consolidate the whole match after round estimation.
	DeferRosterTrim bool

	// align is a test seam for the one-shot alignment. Nil uses
	// minimap.AlignMinimap with MapImage.
	align func(frame image.Image) (minimap.Transform, error)
}

// Analyze extracts frames, detects and tracks minimap markers, and returns the
// per-frame result.
//
// The minimap is aligned once, on the first frame that produces a usable
// transform. Up to Options.AlignSkipFrames leading frames are skipped while the
// alignment fails or scores below MinAlignScore, because the start of a VLR.gg
// clip is usually the broadcast's fly-through with no HUD; the first frame that
// reaches DefaultAcceptAlignScore starts the analysis, and otherwise the
// best-scoring frame of the window is adopted. Only a window in which no frame
// aligns is an error: the analysis does not silently emit empty frames. Tracks
// are matched to the previous frames by proximity: the distance gate is the only
// hard condition, and agent or role disagreements only add a penalty, so a
// marker that one template misreads or whose ring is read as the other team
// continues its track instead of starting a new ID. A track's agent and role are
// the majority of the labels it was observed with, so a single misread frame
// cannot rename a player. An unconfirmed label is backfilled from the track's
// majority, so a frame the margin refused does not create a nameless player.
// Tracks are then merged into players: non-overlapping tracks with the same
// role and agent are one player, and observations of
// players that do not fit the ten-player roster are remapped onto the nearest
// kept player of the same role instead of being dropped wholesale.
// The returned frames are trimmed to the attack and defense players covering the
// most of the window (Options.MaxRoster) so a long analysis cannot grow an
// unbounded roster and one player cannot occupy two bundle slots.
// When ctx is cancelled the error wraps ctx.Err().
func Analyze(ctx context.Context, opts Options) (*Analysis, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := prepare(opts)
	if err != nil {
		return nil, err
	}
	source := cfg.source
	if source == nil {
		source = &vodSource{
			url:     strings.TrimSpace(opts.URL),
			start:   cfg.start,
			end:     cfg.end,
			fps:     cfg.fps,
			dataDir: opts.DataDir,
			outDir:  opts.OutDir,
		}
	}

	detector := cfg.detector
	transform := cfg.transform
	roi := image.Rectangle{}
	if detector != nil {
		roi = transform.ROI(cfg.pad)
	}
	tracker := newTracker(cfg.tracking, cfg.fps, cfg.mapAsset)
	fixedTracker := newFixedSlotTracker(cfg.slotAttack, cfg.slotDefense, cfg.fps, cfg.mapAsset, cfg.mapName)
	var updater frameUpdater = tracker
	profiles := agentProfiles(tracker.profiles)
	if fixedTracker != nil {
		updater = fixedTracker
		profiles = fixedTracker.profiles
	}

	// Until the minimap slot is known every leading frame is only a candidate
	// for alignment. Frames whose alignment fails or is too weak are skipped;
	// the best frame of that window is adopted instead of failing the analysis.
	searching := detector == nil
	attempts := 0
	var best minimap.Transform
	var bestOK bool
	// lastAlignErr and bestSeen explain a window that produced no transform.
	var lastAlignErr error
	bestSeen := math.Inf(-1)

	analysis := &Analysis{
		MapName:    cfg.mapName,
		FPS:        roundFPS(cfg.fps),
		Frames:     []Frame{},
		MapAsset:   cfg.mapAsset,
		FixedSlots: fixedTracker != nil,
	}
	if detector != nil {
		analysis.Transform = transformRecord(transform)
	}

	var pool *detectPool
	var utilCol *minimapUtilCollector
	var portraitMatcher *sideHUDPortraitMatcher
	abilityDet := NewSideHUDAbilityDetector()
	var abilityFrames []SideHUDAbilityFrame
	var utilObs []UtilityObs
	var kfCol *killFeedCollector
	var onnxDetector *minimap.ONNXDetector
	var tally detectTally
	if len(cfg.agentIcons) > 0 {
		portraitMatcher = newSideHUDPortraitMatcher(cfg.agentIcons)
		kfCol = newKillFeedCollector(cfg.agentIcons, cfg.attack, cfg.defense)
	}
	defer func() {
		if pool != nil {
			_ = pool.close()
		}
		if closer, ok := detector.(interface{ Close() error }); ok {
			_ = closer.Close()
		} else if onnxDetector != nil {
			_ = onnxDetector.Close()
		}
	}()

	frameIndex := 0
	err = source.Frames(ctx, func(frame SourceFrame) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if frame.Image == nil || frame.Image.Bounds().Empty() {
			return fmt.Errorf("%w at %d ms", ErrEmptyFrame, frame.TMs)
		}

		if searching {
			attempts++
			// Probe every sampled frame during the dense opening window; past
			// it, probe every couple of seconds so a long pre-game segment (or
			// a VOD without a minimap) does not make the alignment search
			// dominate the run.
			probe := true
			if dense := denseAlignFrames(cfg.fps); attempts > dense {
				stride := int(math.Round(2 * normalizeFPS(cfg.fps)))
				if stride < 1 {
					stride = 1
				}
				probe = (attempts-dense-1)%stride == 0
			}
			if probe {
				aligned, alignErr := cfg.locate(frame.Image)
				if alignErr != nil {
					lastAlignErr = alignErr
				} else {
					aligned = aligned.Normalized()
					if aligned.Size <= 0 || math.IsNaN(aligned.Score) || math.IsInf(aligned.Score, 0) {
						lastAlignErr = fmt.Errorf("invalid transform %+v", aligned)
					} else {
						lastAlignErr = nil
						if aligned.Score > bestSeen {
							bestSeen = aligned.Score
						}
						if aligned.Score >= cfg.minAlign && (!bestOK || aligned.Score > best.Score) {
							best, bestOK = aligned, true
						}
					}
				}
			}
			switch {
			case bestOK && best.Score >= cfg.acceptAlign:
			case attempts > cfg.alignSkip:
				if !bestOK {
					return cfg.alignFailure(attempts, lastAlignErr, bestSeen)
				}
			default:
				return nil
			}
			next, onnxDet, err := cfg.newDetector(ctx, best)
			if err != nil {
				return err
			}
			if onnxDet != nil {
				onnxDetector = onnxDet
				roi = best.ROI(cfg.pad)
				analysis.Warnings = append(analysis.Warnings,
					fmt.Sprintf("minimap detector: using the ONNX model %s", cfg.onnxModel))
			} else if classical, ok := next.(*minimap.ClassicalDetector); ok {
				if missing := classical.MissingTemplates(); len(missing) > 0 {
					analysis.Warnings = append(analysis.Warnings, fmt.Sprintf(
						"%d agent templates are missing: %s", len(missing), strings.Join(missing, ", ")))
				}
				roi = classical.ROI()
			}
			detector = next
			transform = best
			analysis.Transform = transformRecord(best)
			searching = false
		}

		if utilCol == nil && cfg.mapImage != nil && transform.Size > 0 {
			utilCol = newMinimapUtilCollector(cfg.mapImage, transform, cfg.fps, cfg.uvPerCm)
		}
		if utilCol != nil {
			utilCol.AddFrame(frame.TMs, frame.Image)
		}
		if sh := sampleBroadcastHUD(frame.Image, frame.TMs); sh.Visible || sh.SpikePlanted {
			analysis.SideHUD = append(analysis.SideHUD, sh)
			if sh.Visible && portraitMatcher != nil {
				portraitMatcher.observe(frame.Image, sh)
			}
			abilityFrames = append(abilityFrames, abilityDet.SampleFrame(frame.TMs, frame.Image, sh.Visible, sh.HP))
		}
		if kfCol != nil {
			kfCol.AddFrame(frame.TMs, frame.Image)
		}
		if pool == nil {
			if _, safe := detector.(*minimap.ClassicalDetector); safe && runtime.NumCPU() > 1 {
				pool = startDetectPool(detector, roi, transform, updater, analysis, &tally)
			}
		}
		if pool != nil {
			if submitErr := pool.submit(frameIndex, frame.TMs, frame.Image); submitErr != nil {
				return submitErr
			}
			frameIndex++
			return nil
		}

		candidates, err := detector.Detect(frame.Image, roi)
		if err != nil {
			return fmt.Errorf("vodanalyze: detect at %d ms: %w", frame.TMs, err)
		}
		if utilDet, ok := detector.(minimap.UtilityDetector); ok && frameIndex%2 == 0 {
			if ucands, uerr := utilDet.DetectUtilities(frame.Image, roi); uerr == nil {
				for _, u := range ucands {
					utilObs = append(utilObs, UtilityObs{
						TMs:       frame.TMs,
						U:         u.U,
						V:         u.V,
						Kind:      string(u.Kind),
						Slug:      u.Slug,
						Team:      u.Team,
						AgentHint: u.AgentHint,
						Conf:      u.Conf,
					})
				}
			}
		}
		tally.add(len(candidates))
		analysis.Frames = append(analysis.Frames, Frame{
			TMs:    frame.TMs,
			Agents: updater.updateAt(frameIndex, frame.TMs, candidates, transform),
		})
		frameIndex++
		return nil
	})
	var poolErr error
	if pool != nil {
		poolErr = pool.close()
		pool = nil
	}
	if err != nil {
		return nil, err
	}
	if poolErr != nil {
		return nil, poolErr
	}
	if searching && attempts > 0 {
		// The source ended inside the alignment window: report the alignment
		// failure rather than blaming an empty range.
		return nil, cfg.alignFailure(attempts, lastAlignErr, bestSeen)
	}
	if len(analysis.Frames) == 0 {
		return nil, ErrNoFrames
	}
	if kfCol != nil {
		analysis.KillFeed = kfCol.Finalize()
	}
	var atkUniverse, defUniverse []string
	teamA := uniqueAgents(opts.TeamAAgents)
	teamB := uniqueAgents(opts.TeamBAgents)
	leftAtkVotes, leftDefVotes := 0, 0
	for _, sh := range analysis.SideHUD {
		if !sh.Visible {
			continue
		}
		if sh.LeftIsAttacker {
			leftAtkVotes++
		} else {
			leftDefVotes++
		}
	}
	if portraitMatcher != nil {
		if len(teamA) > 0 && len(teamB) > 0 {
			resolved, leftIsTeamA := portraitMatcher.ResolveTeams(teamA, teamB)
			analysis.SideHUDAgents = resolved
			totalVotes := leftAtkVotes + leftDefVotes
			if totalVotes > 0 {
				singleLeftAtk := leftAtkVotes*100 >= totalVotes*85
				singleLeftDef := leftDefVotes*100 >= totalVotes*85
				leftTeam, rightTeam := teamB, teamA
				if leftIsTeamA {
					leftTeam, rightTeam = teamA, teamB
				}
				if singleLeftAtk {
					atkUniverse, defUniverse = leftTeam, rightTeam
				} else if singleLeftDef {
					defUniverse, atkUniverse = leftTeam, rightTeam
				}
			}
		} else if leftAtkVotes > leftDefVotes {
			analysis.SideHUDAgents = portraitMatcher.Resolve(cfg.attack, cfg.defense)
		} else {
			analysis.SideHUDAgents = portraitMatcher.Resolve(cfg.defense, cfg.attack)
		}
	}
	backfillAgentLabels(analysis.Frames)
	analysis.Profiles = AgentProfiles(profiles)
	if !cfg.deferRosterTrim && !analysis.FixedSlots {
		var rosterStats RosterStats
		analysis.Frames, rosterStats = trimRosterOn(analysis.Frames, cfg.maxRoster, cfg.fps,
			newRosterSpace(cfg.mapAsset, cfg.mapName))
		rebalanceWarnings, _ := rebalanceAgentLabelsWithUniverse(analysis.Frames, tracker.profiles, atkUniverse, defUniverse)
		analysis.Warnings = append(analysis.Warnings, rebalanceWarnings...)
		if rosterStats.RemappedObservations > 0 || rosterStats.DroppedObservations > 0 {
			analysis.RosterStats = &rosterStats
			analysis.Warnings = append(analysis.Warnings, fmt.Sprintf(
				"the roster bound kept %d players from %d track IDs: remapped %d observations to the nearest kept same-role player; dropped %d observations with no kept player within the remap gate",
				rosterStats.KeptPlayers, rosterStats.TrackIDs,
				rosterStats.RemappedObservations, rosterStats.DroppedObservations))
		}
	}
	if utilCol != nil {
		analysis.SpikeSamples, analysis.Smokes = utilCol.Finalize(analysis.Frames)
	}
	if len(abilityFrames) > 0 {
		analysis.AbilityChargeDrops = DetectAbilityChargeDrops(abilityFrames, 2)
	}
	if len(utilObs) > 0 {
		analysis.Utilities = ClusterUtilities(utilObs)
	}
	fillDetectorTelemetry(analysis, detectorBackendName(detector), tally.markers, tally.frames)
	return analysis, nil
}

type detectTally struct {
	markers int64
	frames  int64
}

func (t *detectTally) add(n int) {
	t.markers += int64(n)
	t.frames++
}

func detectorBackendName(detector minimap.Detector) string {
	switch detector.(type) {
	case *minimap.ONNXDetector:
		return "onnx"
	case *minimap.DualONNXDetector:
		return "onnx-dual"
	case *minimap.ClassicalDetector:
		return "classical"
	}
	return ""
}

func fillDetectorTelemetry(analysis *Analysis, backend string, markers, frames int64) {
	if analysis == nil || backend == "" || frames <= 0 {
		return
	}
	analysis.DetectorBackend = backend
	analysis.MeanDetectionsPerFrame = roundTo(float64(markers)/float64(frames), scoreDecimals)
}

// alignFailure explains why the leading frames produced no usable transform.
// The error still wraps ErrAlignment; the cause is the last hard failure, or a
// description of the best score seen when every frame produced a transform that
// was merely too weak.
func (c *config) alignFailure(attempts int, lastErr error, bestSeen float64) error {
	const hint = "; the clip may start before gameplay, the VOD may have no minimap (e.g. a costream), or the selected map may not match"
	if lastErr != nil && math.IsInf(bestSeen, -1) {
		return fmt.Errorf("%w: no frame of the first %d aligned: %w%s", ErrAlignment, attempts, lastErr, hint)
	}
	if math.IsInf(bestSeen, -1) {
		return fmt.Errorf("%w: no frame of the first %d aligned%s", ErrAlignment, attempts, hint)
	}
	return fmt.Errorf("%w: no frame of the first %d scored at least %.4f (best %.4f)%s",
		ErrAlignment, attempts, c.minAlign, bestSeen, hint)
}

// config is Options after validation and defaulting.
type config struct {
	mapName string
	fps     float64
	start   float64
	end     float64
	pad     int

	source    FrameSource
	detector  minimap.Detector
	transform minimap.Transform

	mapImage        image.Image
	mapAsset        *assets.MapAsset
	uvPerCm         float64
	agentIcons      map[string]image.Image
	background      image.Image
	attack          []string
	defense         []string
	slotAttack      []string
	slotDefense     []string
	minAlign        float64
	alignSkip       int
	acceptAlign     float64
	locate          func(image.Image) (minimap.Transform, error)
	tracking        TrackingOptions
	maxRoster       int
	deferRosterTrim bool

	dataDir     string
	onnxModel   string
	onnxClasses string
	onnxReady   bool
}

// prepare validates Options and resolves the default detector's inputs.
func prepare(opts Options) (*config, error) {
	mapName := strings.TrimSpace(opts.MapName)
	if mapName == "" {
		return nil, ErrInvalidMap
	}
	start, end, err := normalizeRange(opts.StartSec, opts.EndSec, opts.Source == nil)
	if err != nil {
		return nil, err
	}
	fps := normalizeFPS(opts.FPS)
	tracking, err := normalizeTracking(opts.Tracking, fps)
	if err != nil {
		return nil, err
	}
	maxRoster := opts.MaxRoster
	if maxRoster == 0 {
		maxRoster = DefaultMaxRoster
	}
	if opts.Pad < 0 {
		return nil, fmt.Errorf("vodanalyze: pad %d is negative", opts.Pad)
	}
	if opts.Source == nil && strings.TrimSpace(opts.URL) == "" {
		return nil, ErrMissingURL
	}

	cfg := &config{
		mapName:         mapName,
		fps:             fps,
		start:           start,
		end:             end,
		pad:             opts.Pad,
		source:          opts.Source,
		detector:        opts.Detector,
		tracking:        tracking,
		maxRoster:       maxRoster,
		deferRosterTrim: opts.DeferRosterTrim,
	}
	cfg.mapAsset = opts.MapAsset
	if cfg.mapAsset == nil && opts.Store != nil {
		if meta, metaErr := opts.Store.GetMetadata(); metaErr == nil {
			cfg.mapAsset = replay.ResolveMapAsset(mapName, meta)
		}
	}
	cfg.uvPerCm = uvPerCmForMap(cfg.mapAsset)
	cfg.attack = uniqueAgents(opts.AttackAgents)
	cfg.defense = uniqueAgents(opts.DefenseAgents)
	cfg.slotAttack, cfg.slotDefense = fixedSlotRosters(cfg.attack, cfg.defense, opts.TeamAAgents, opts.TeamBAgents, opts.TeamAFirstHalfSide)
	if cfg.detector != nil {
		transform := opts.Transform.Normalized()
		if transform.Size <= 0 {
			return nil, ErrMissingTransform
		}
		cfg.transform = transform
		return cfg, nil
	}
	if len(cfg.attack)+len(cfg.defense) == 0 {
		return nil, ErrNoAgents
	}
	cfg.background = opts.Background
	cfg.minAlign = opts.MinAlignScore
	if math.IsNaN(cfg.minAlign) || math.IsInf(cfg.minAlign, 0) || cfg.minAlign <= 0 {
		cfg.minAlign = DefaultMinAlignScore
	}
	cfg.alignSkip = opts.AlignSkipFrames
	if cfg.alignSkip == 0 {
		cfg.alignSkip = defaultAlignSkipFrames(fps)
	}
	if cfg.alignSkip < 0 {
		cfg.alignSkip = 0
	}
	cfg.acceptAlign = DefaultAcceptAlignScore
	if cfg.minAlign > cfg.acceptAlign {
		cfg.acceptAlign = cfg.minAlign
	}

	cfg.mapImage = opts.MapImage
	if cfg.mapImage == nil && opts.Store != nil {
		cfg.mapImage, err = minimap.LoadMapIcon(opts.Store, mapName)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoMapImage, err)
		}
	}
	requestedIcons := append(append([]string{}, cfg.attack...), cfg.defense...)
	cfg.agentIcons = opts.AgentIcons
	if cfg.agentIcons == nil {
		if opts.Store == nil {
			return nil, ErrNoAgentIcons
		}
		loaded, _, err := minimap.LoadAgentIconsAvailable(opts.Store, requestedIcons)
		if err != nil {
			return nil, fmt.Errorf("vodanalyze: load agent icons: %w", err)
		}
		cfg.agentIcons = loaded
	}
	resolved := 0
	for _, slug := range requestedIcons {
		if cfg.agentIcons[slug] != nil {
			resolved++
		}
	}
	if resolved == 0 {
		return nil, fmt.Errorf("%w: no icon for %s", ErrNoAgentIcons, strings.Join(requestedIcons, ", "))
	}

	cfg.locate = opts.align
	if cfg.locate == nil {
		if cfg.mapImage == nil {
			return nil, ErrNoMapImage
		}
		mapImage := cfg.mapImage
		alignOptions := opts.AlignOptions
		cfg.locate = func(frame image.Image) (minimap.Transform, error) {
			return minimap.AlignMinimap(frame, mapImage, alignOptions)
		}
	}
	cfg.dataDir = onnxDataDir(opts)
	cfg.onnxModel, cfg.onnxClasses, cfg.onnxReady = minimap.ResolveONNXModel(cfg.dataDir)
	return cfg, nil
}

func onnxDataDir(opts Options) string {
	if dir := strings.TrimSpace(opts.DataDir); dir != "" {
		return dir
	}
	if opts.Store == nil {
		return ""
	}
	for _, key := range []string{"VLREPLAY_DATA_DIR", "V2T_GO_DATA_DIR"} {
		if dir := strings.TrimSpace(os.Getenv(key)); dir != "" {
			return dir
		}
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "vlreplay")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".vlreplay")
	}
	return ""
}

func onnxRuntimePath(ctx context.Context, dataDir string) (string, bool) {
	if path := strings.TrimSpace(os.Getenv("VLREPLAY_ONNXRUNTIME_DLL")); path != "" {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path, true
		}
		return "", false
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", false
	}
	dll := filepath.Join(dataDir, "runtime", "onnxruntime.dll")
	if st, err := os.Stat(dll); err != nil || st.IsDir() {
		return "", false
	}
	path, err := infer.ResolveRuntime(ctx, dataDir)
	if err != nil {
		return "", false
	}
	return path, true
}

// newDetector builds the default detector for the aligned transform.
func (c *config) newDetector(ctx context.Context, transform minimap.Transform) (minimap.Detector, *minimap.ONNXDetector, error) {
	if c.onnxReady {
		if runtimePath, ok := onnxRuntimePath(ctx, c.dataDir); ok {
			onnxAttack, onnxDefense := c.attack, c.defense
			if len(c.slotAttack) > 0 && len(c.slotDefense) > 0 {
				onnxAttack, onnxDefense = c.slotAttack, c.slotDefense
			}
			detector, err := minimap.NewONNXDetector(minimap.ONNXConfig{
				ModelPath:     c.onnxModel,
				ClassesPath:   c.onnxClasses,
				RuntimePath:   runtimePath,
				Transform:     transform,
				AttackAgents:  onnxAttack,
				DefenseAgents: onnxDefense,
				Map:           c.mapImage,
				Background:    c.background,
			})
			if err == nil {
				if secModel, secClasses, ok := resolveSecondaryUtilityONNX(c.onnxModel); ok {
					if secDet, serr := minimap.NewONNXDetector(minimap.ONNXConfig{
						ModelPath:   secModel,
						ClassesPath: secClasses,
						RuntimePath: runtimePath,
						Transform:   transform,
						Map:         c.mapImage,
						Background:  c.background,
					}); serr == nil {
						if dual, derr := minimap.NewDualONNXDetector(detector, secDet); derr == nil {
							return dual, detector, nil
						}
						_ = secDet.Close()
					}
				}
				return detector, detector, nil
			}
		}
	}
	detector, err := minimap.NewClassicalDetector(minimap.ClassicalConfig{
		Transform:     transform,
		AgentIcons:    c.agentIcons,
		AttackAgents:  c.attack,
		DefenseAgents: c.defense,
		Background:    c.background,
		Map:           c.mapImage,
		Pad:           c.pad,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("vodanalyze: build classical detector: %w", err)
	}
	return detector, nil, nil
}

// normalizeRange validates the requested window.
func normalizeRange(start, end float64, bounded bool) (float64, float64, error) {
	if math.IsNaN(start) || math.IsNaN(end) || math.IsInf(start, 0) || math.IsInf(end, 0) {
		return 0, 0, fmt.Errorf("%w: positions must be finite", ErrInvalidRange)
	}
	if start < 0 {
		return 0, 0, fmt.Errorf("%w: start %.3f is negative", ErrInvalidRange, start)
	}
	if end <= start {
		return 0, 0, fmt.Errorf("%w: end %.3f must be greater than start %.3f", ErrInvalidRange, end, start)
	}
	if bounded && end-start > MaxRangeSeconds {
		return 0, 0, fmt.Errorf("%w: %.0fs requested (limit %ds)", ErrRangeTooLong, end-start, MaxRangeSeconds)
	}
	return start, end, nil
}

// normalizeFPS clamps the sampling rate into [MinFPS, MaxFPS].
func normalizeFPS(fps float64) float64 {
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return DefaultFPS
	}
	if fps < MinFPS {
		return MinFPS
	}
	if fps > MaxFPS {
		return MaxFPS
	}
	return fps
}

// uvPerCmForMap returns normalised minimap units per world centimetre. Map
// multipliers are UV per world centimetre, so their magnitude is the scale; a
// missing asset falls back to the standard VALORANT minimap scale.
func uvPerCmForMap(mapAsset *assets.MapAsset) float64 {
	if mapAsset != nil {
		if scale := math.Abs(mapAsset.XMultiplier); scale > 0 && !math.IsInf(scale, 0) {
			return scale
		}
		if scale := math.Abs(mapAsset.YMultiplier); scale > 0 && !math.IsInf(scale, 0) {
			return scale
		}
	}
	return fallbackUVPerCm
}

func fixedSlotRosters(attack, defense, teamA, teamB []string, firstHalfSide string) ([]string, []string) {
	teamA = uniqueAgents(teamA)
	teamB = uniqueAgents(teamB)
	if len(teamA) == replay.TeamSize && len(teamB) == replay.TeamSize {
		if normalizeRosterSide(firstHalfSide) == "def" {
			return teamB, teamA
		}
		return teamA, teamB
	}
	if len(attack) == replay.TeamSize && len(defense) == replay.TeamSize {
		return attack, defense
	}
	return nil, nil
}

// defaultMaxAgeFrames is the time-based track lifetime in frames.
func defaultMaxAgeFrames(fps float64) int {
	return int(math.Ceil(float64(DefaultMaxAgeMs) / 1000 * normalizeFPS(fps)))
}

// defaultAlignSkipFrames is the time-based leading-frame window in frames.
func defaultAlignSkipFrames(fps float64) int {
	return int(math.Ceil(float64(DefaultAlignSkipMs) / 1000 * normalizeFPS(fps)))
}

// denseAlignFrames is how many leading frames are probed at the full sampling
// rate; past it alignment is attempted every couple of seconds.
func denseAlignFrames(fps float64) int {
	return int(math.Ceil(float64(alignDenseWindowMs) / 1000 * normalizeFPS(fps)))
}

// normalizeTracking applies defaults and rejects impossible values.
func normalizeTracking(opts TrackingOptions, fps float64) (TrackingOptions, error) {
	if opts.MaxAge == 0 {
		opts.MaxAge = defaultMaxAgeFrames(fps)
	}
	if opts.MaxAge < 0 {
		return TrackingOptions{}, fmt.Errorf("%w: MaxAge %d is negative", ErrInvalidTracking, opts.MaxAge)
	}
	if opts.MaxIDs == 0 {
		opts.MaxIDs = DefaultMaxIDs
	}
	if opts.MaxIDs < 0 {
		return TrackingOptions{}, fmt.Errorf("%w: MaxIDs %d is negative", ErrInvalidTracking, opts.MaxIDs)
	}
	if math.IsNaN(opts.MaxDistanceFraction) || math.IsInf(opts.MaxDistanceFraction, 0) {
		return TrackingOptions{}, fmt.Errorf("%w: MaxDistanceFraction must be finite", ErrInvalidTracking)
	}
	if opts.MaxDistanceFraction < 0 || opts.MaxDistanceFraction > 1 {
		return TrackingOptions{}, fmt.Errorf("%w: MaxDistanceFraction %.3f is outside (0, 1]",
			ErrInvalidTracking, opts.MaxDistanceFraction)
	}
	return opts, nil
}

// isDefenseRole reports whether a candidate role names the defending side. The
// classical detector reports "def"; accepted aliases keep the roster split
// correct for a caller-supplied detector.
func isDefenseRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "def", "defense", "defence", "defender":
		return true
	default:
		return false
	}
}

// uniqueAgents trims and de-duplicates agent slugs.
func uniqueAgents(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, slug := range in {
		slug = strings.TrimSpace(slug)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
	}
	return out
}

// transformRecord converts the detector transform into the JSON contract.
func transformRecord(t minimap.Transform) Transform {
	t = t.Normalized()
	return Transform{
		RotK:  t.RotK,
		X0:    t.X0,
		Y0:    t.Y0,
		Size:  t.Size,
		Score: roundScore(t.Score),
	}
}

type detectSlot struct {
	idx        int
	tMs        int64
	img        image.Image
	candidates []minimap.Candidate
	err        error
	done       chan struct{}
}

type detectPool struct {
	roi      image.Rectangle
	jobs     chan *detectSlot
	ordered  chan *detectSlot
	colDone  chan struct{}
	mu       sync.Mutex
	firstErr error
	closed   bool
	wg       sync.WaitGroup
}

func startDetectPool(detector minimap.Detector, roi image.Rectangle, transform minimap.Transform, tracker frameUpdater, analysis *Analysis, tally *detectTally) *detectPool {
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 2 {
		workers = 2
	}
	p := &detectPool{
		roi:     roi,
		jobs:    make(chan *detectSlot, workers*2),
		ordered: make(chan *detectSlot, workers*2),
		colDone: make(chan struct{}),
	}
	for i := 0; i < workers; i++ {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for slot := range p.jobs {
				if p.err() == nil {
					slot.candidates, slot.err = detector.Detect(slot.img, roi)
				}
				slot.img = nil
				close(slot.done)
			}
		}()
	}
	go func() {
		defer close(p.colDone)
		for slot := range p.ordered {
			<-slot.done
			if p.err() != nil {
				continue
			}
			if slot.err != nil {
				p.setErr(fmt.Errorf("vodanalyze: detect at %d ms: %w", slot.tMs, slot.err))
				continue
			}
			if tally != nil {
				tally.add(len(slot.candidates))
			}
			analysis.Frames = append(analysis.Frames, Frame{
				TMs:    slot.tMs,
				Agents: tracker.updateAt(slot.idx, slot.tMs, slot.candidates, transform),
			})
		}
	}()
	return p
}

func (p *detectPool) err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.firstErr
}

func (p *detectPool) setErr(err error) {
	p.mu.Lock()
	if p.firstErr == nil {
		p.firstErr = err
	}
	p.mu.Unlock()
}

func (p *detectPool) submit(idx int, tMs int64, src image.Image) error {
	if err := p.err(); err != nil {
		return err
	}
	slot := &detectSlot{
		idx:  idx,
		tMs:  tMs,
		img:  cropROIImage(src, p.roi),
		done: make(chan struct{}),
	}
	p.jobs <- slot
	p.ordered <- slot
	return p.err()
}

func (p *detectPool) close() error {
	if p.closed {
		return p.err()
	}
	p.closed = true
	close(p.jobs)
	close(p.ordered)
	p.wg.Wait()
	<-p.colDone
	return p.err()
}

func cropROIImage(src image.Image, roi image.Rectangle) image.Image {
	b := roi.Intersect(src.Bounds())
	if b.Empty() {
		return src
	}
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)
	return dst
}

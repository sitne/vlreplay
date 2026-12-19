package solver

import (
	"errors"
	"math"
	"sort"
)

func Solve(input RoundInput, cfg Config) (RoundOutput, error) {
	cfg = normalizeConfig(cfg)
	maxSpeed := input.MaxSpeedCmPerSec
	if maxSpeed <= 0 {
		maxSpeed = cfg.MaxSpeedCmPerSec
	}
	if maxSpeed <= 0 {
		return RoundOutput{}, errors.New("solver: max speed must be positive")
	}

	sorted := make([]indexedObs, len(input.Observations))
	for i, o := range input.Observations {
		sorted[i] = indexedObs{origIdx: i, obs: o}
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].obs.TMs < sorted[j].obs.TMs })

	timestamps := buildTimeline(sorted, input)
	perSlot, assignments, diag := assignObservations(sorted, input, cfg, maxSpeed)
	out := RoundOutput{Timestamps: timestamps, Assignments: assignments, Diagnostics: diag}

	for slot := 0; slot < NumSlots; slot++ {
		segments, breaks := splitIntoSegments(perSlot[slot], slot, input.DeathIntervals, cfg, maxSpeed)
		out.Diagnostics.SegmentBreaks += breaks
		smoothedSegs := make([][]smoothedNode, len(segments))
		for sIdx, seg := range segments {
			smoothedSegs[sIdx] = rtsSmoothSegment(seg, cfg, maxSpeed)
		}
		out.Tracks[slot] = buildSlotTrack(slot, timestamps, smoothedSegs, input, cfg)
	}
	return out, nil
}

func normalizeConfig(cfg Config) Config {
	def := DefaultConfig()
	if cfg.MaxSpeedCmPerSec <= 0 {
		cfg.MaxSpeedCmPerSec = def.MaxSpeedCmPerSec
	}
	if cfg.TeleportDistCm <= 0 {
		cfg.TeleportDistCm = def.TeleportDistCm
	}
	if cfg.MaxGapInterpolateMs <= 0 {
		cfg.MaxGapInterpolateMs = def.MaxGapInterpolateMs
	}
	if cfg.MaxHoldMs <= 0 {
		cfg.MaxHoldMs = def.MaxHoldMs
	}
	if cfg.UnassignedCost <= 0 {
		cfg.UnassignedCost = def.UnassignedCost
	}
	if cfg.ProcessNoisePosCm <= 0 {
		cfg.ProcessNoisePosCm = def.ProcessNoisePosCm
	}
	if cfg.ProcessNoiseVelCm <= 0 {
		cfg.ProcessNoiseVelCm = def.ProcessNoiseVelCm
	}
	if cfg.MeasNoisePosCm <= 0 {
		cfg.MeasNoisePosCm = def.MeasNoisePosCm
	}
	return cfg
}

func buildTimeline(sorted []indexedObs, input RoundInput) []int64 {
	tsMap := make(map[int64]struct{}, len(sorted))
	for _, io := range sorted {
		tsMap[io.obs.TMs] = struct{}{}
	}
	for _, sh := range input.SpawnHints {
		tsMap[sh.TMs] = struct{}{}
	}
	start, end := input.StartMs, input.EndMs
	if len(sorted) > 0 {
		if start == 0 && end == 0 {
			start, end = sorted[0].obs.TMs, sorted[len(sorted)-1].obs.TMs
		} else if end < start {
			end = sorted[len(sorted)-1].obs.TMs
		}
	}
	if input.SampleStepMs > 0 && end >= start {
		for t := start; t <= end; t += input.SampleStepMs {
			tsMap[t] = struct{}{}
		}
	}
	ts := make([]int64, 0, len(tsMap))
	for t := range tsMap {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
	return ts
}

func buildSlotTrack(slot int, timestamps []int64, segs [][]smoothedNode, input RoundInput, cfg Config) []SlotState {
	track := make([]SlotState, len(timestamps))
	type segNode struct {
		segIdx int
		node   smoothedNode
	}
	var all []segNode
	for sIdx, seg := range segs {
		for _, n := range seg {
			all = append(all, segNode{segIdx: sIdx, node: n})
		}
	}
	cursor := 0
	for ti, tMs := range timestamps {
		if isDeadAt(input.DeathIntervals, slot, tMs, cfg.DeathMaskMarginMs) {
			var lastPos Vec2
			if cursor > 0 && cursor-1 < len(all) {
				lastPos = all[cursor-1].node.pos
			}
			track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: false, Pos: lastPos, Confidence: 0, Source: SourceHeld, ObsIndex: -1}
			continue
		}
		for cursor < len(all) && all[cursor].node.tMs < tMs {
			cursor++
		}
		if cursor < len(all) && all[cursor].node.tMs == tMs {
			n := all[cursor].node
			track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: true, Pos: n.pos, Vel: n.vel, HasView: n.hasView, ViewAngleRad: n.viewAngleRad, Confidence: clamp(n.quality, 0.05, 1.0), Source: SourceObserved, ObsIndex: n.obsIndex}
			continue
		}
		hasPrev, hasNext := cursor > 0, cursor < len(all)
		if hasPrev && hasNext && all[cursor-1].segIdx == all[cursor].segIdx {
			p, nx := all[cursor-1].node, all[cursor].node
			dtMs := nx.tMs - p.tMs
			if dtMs > 0 && dtMs <= cfg.MaxGapInterpolateMs {
				alpha := float64(tMs-p.tMs) / float64(dtMs)
				pos := Vec2{X: p.pos.X + alpha*(nx.pos.X-p.pos.X), Y: p.pos.Y + alpha*(nx.pos.Y-p.pos.Y)}
				vel := Vec2{X: (nx.pos.X - p.pos.X) / (float64(dtMs) / 1000.0), Y: (nx.pos.Y - p.pos.Y) / (float64(dtMs) / 1000.0)}
				hasView, ang := p.hasView, p.viewAngleRad
				if p.hasView && nx.hasView {
					ang = wrapAngle(p.viewAngleRad + alpha*angleDiff(nx.viewAngleRad, p.viewAngleRad))
				} else if nx.hasView {
					hasView, ang = true, nx.viewAngleRad
				}
				conf := clamp(0.85*math.Min(p.quality, nx.quality)*(1.0-0.3*float64(dtMs)/float64(cfg.MaxGapInterpolateMs)), 0.05, 0.95)
				track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: true, Pos: pos, Vel: vel, HasView: hasView, ViewAngleRad: ang, Confidence: conf, Source: SourceOccludedInterpolated, ObsIndex: -1}
				continue
			}
		}
		if hasPrev {
			p := all[cursor-1].node
			gap := tMs - p.tMs
			if gap >= 0 && gap <= cfg.MaxHoldMs {
				conf := clamp(0.5*p.quality*(1.0-0.5*float64(gap)/float64(cfg.MaxHoldMs)), 0.05, 0.6)
				track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: true, Pos: p.pos, HasView: p.hasView, ViewAngleRad: p.viewAngleRad, Confidence: conf, Source: SourceHeld, ObsIndex: -1}
				continue
			}
		}
		if sh, ok := nearestSpawnHint(input.SpawnHints, slot, tMs); ok {
			track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: true, Pos: sh.Pos, Confidence: clamp(sh.Confidence, 0.1, 0.6), Source: SourceInferredFromHUD, ObsIndex: -1}
			continue
		}
		track[ti] = SlotState{Slot: slot, TMs: tMs, Alive: true, Confidence: 0, Source: SourceHeld, ObsIndex: -1}
	}
	return track
}

package vrf

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

const bombEquippableClass = "BombEquippable.BombEquippable_C"

// looseCarrierClasses name the owner classes that mean nobody is carrying the
// spike (it is on the floor or mid-air after a drop).
var looseCarrierClasses = []string{"EquippableGroundPickup_C", "EquippablePickupProjectile_C"}

// bombDestinationRe matches a BombDestination_<site>_ net-guid path.
var bombDestinationRe = regexp.MustCompile(`BombDestination_([A-Z])_`)

type carrierInterval struct {
	from    int64
	to      *int64
	bomb    int64
	owner   int64
	kind    string
	slot    *int
	inHand  bool
	ownerCP string
}

// extractSpikeCarrier ports vrfkit's extract_spike_carrier.py: every
// BombEquippable_C.Owner write starts a custody interval, and the owner's class
// / instigator decides whether the spike is held by a player, by a proxy
// (Gekko's Wingman), loose, or unknown.
func extractSpikeCarrier(fields []FieldRow, actors []ActorRow, pawnToSlot map[int64]int) []replay.SpikeCarrierPoint {
	guidClass := make(map[int64]string, len(actors))
	bombClose := make(map[int64]int64, 8)
	bombs := make(map[int64]bool, 8)
	for _, a := range actors {
		if a.ClassPath != "" {
			if _, ok := guidClass[a.ActorNetGUID]; !ok {
				guidClass[a.ActorNetGUID] = a.ClassPath
			}
		}
		if strings.Contains(a.ClassPath, bombEquippableClass) {
			bombs[a.ActorNetGUID] = true
			if a.Event == "close" {
				if _, ok := bombClose[a.ActorNetGUID]; !ok {
					bombClose[a.ActorNetGUID] = a.TimeMs
				}
			}
		}
	}
	instigator := make(map[int64]int64, 256)
	type ownerWrite struct {
		t     int64
		pkt   int64
		owner int64
	}
	ownerLog := make(map[int64][]ownerWrite, 8)
	inHand := make(map[[2]int64][]int64, 256)
	for i := range fields {
		f := &fields[i]
		switch f.FieldName {
		case "Instigator":
			if v, ok := fieldInt(f); ok && v > 0 {
				if _, exists := instigator[f.ActorNetGUID]; !exists {
					instigator[f.ActorNetGUID] = v
				}
			}
		case "Owner":
			if f.GroupPath == nil || !strings.Contains(*f.GroupPath, bombEquippableClass) || f.ValueI64 == nil {
				continue
			}
			var pkt int64
			if f.PacketID != nil {
				pkt = *f.PacketID
			}
			ownerLog[f.ActorNetGUID] = append(ownerLog[f.ActorNetGUID], ownerWrite{f.TimeMs, pkt, *f.ValueI64})
		case "CurrentEquippable", "NewCurrentEquippable":
			if f.GroupPath == nil || !strings.HasSuffix(*f.GroupPath, "AresInventory") || f.ValueI64 == nil {
				continue
			}
			if bombs[*f.ValueI64] {
				key := [2]int64{f.ActorNetGUID, *f.ValueI64}
				inHand[key] = append(inHand[key], f.TimeMs)
			}
		}
	}

	var intervals []carrierInterval
	for bomb, log := range ownerLog {
		sort.SliceStable(log, func(i, j int) bool {
			if log[i].t != log[j].t {
				return log[i].t < log[j].t
			}
			return log[i].pkt < log[j].pkt
		})
		for n := range log {
			w := log[n]
			var end *int64
			if n+1 < len(log) {
				e := log[n+1].t
				end = &e
			} else if c, ok := bombClose[bomb]; ok {
				end = &c
			}
			owner := w.owner
			leaf := leafOf(guidClass[owner])
			kind := "unknown"
			var slotPtr *int
			if s, ok := pawnToSlot[owner]; ok {
				kind = "player"
				s := s
				slotPtr = &s
			} else {
				for _, loose := range looseCarrierClasses {
					if strings.Contains(leaf, loose) {
						kind = "loose"
						break
					}
				}
			}
			if kind == "unknown" {
				if src, ok := instigator[owner]; ok {
					if s, ok := pawnToSlot[src]; ok {
						kind = "proxy"
						s := s
						slotPtr = &s
					}
				}
			}
			held := inHand[[2]int64{owner, bomb}]
			hand := false
			for _, h := range held {
				if w.t <= h && (end == nil || h <= *end) {
					hand = true
					break
				}
			}
			intervals = append(intervals, carrierInterval{
				from: w.t, to: end, bomb: bomb, owner: owner, kind: kind,
				slot: slotPtr, inHand: hand, ownerCP: guidClass[owner],
			})
		}
	}
	sort.SliceStable(intervals, func(i, j int) bool {
		if intervals[i].from != intervals[j].from {
			return intervals[i].from < intervals[j].from
		}
		return intervals[i].bomb < intervals[j].bomb
	})

	out := make([]replay.SpikeCarrierPoint, 0, len(intervals))
	for _, iv := range intervals {
		out = append(out, replay.SpikeCarrierPoint{
			T:      iv.from,
			Kind:   iv.kind,
			Slot:   iv.slot,
			InHand: iv.inHand,
			Pos:    nil,
		})
	}
	return out
}

// carrierSlotAt returns the slot of the last carrier interval covering tMs.
func carrierSlotAt(timeline []replay.SpikeCarrierPoint, tMs int64) *int {
	var slot *int
	for i := range timeline {
		if timeline[i].T > tMs {
			break
		}
		slot = timeline[i].Slot
	}
	return slot
}

// extractSpikeProgress ports vlrr's plant/defuse progress walk:
// HighestProgress on BombDestination actors is a 0..4 plant progress, and
// DefuseProgress on the TimedBomb is 0..7. Both are normalised to 0..1 and
// thinned to 0.03 steps the way vlrr does.
func extractSpikeProgress(
	fields []FieldRow,
	actors []ActorRow,
	netGUIDs []NetGUIDRow,
	rounds []replay.Round,
	pawnToSlot map[int64]int,
	carrier []replay.SpikeCarrierPoint,
) ([]replay.SpikeProgressPoint, map[int]int) {
	pathOf := make(map[int64]string, len(netGUIDs))
	for _, ng := range netGUIDs {
		if ng.Path != nil && *ng.Path != "" {
			pathOf[ng.NetGUID] = *ng.Path
		}
	}
	bombDest := make(map[int64]bool, 8)
	for guid, p := range pathOf {
		if bombDestinationRe.MatchString(p) {
			bombDest[guid] = true
		}
	}
	timedBomb := make(map[int64]bool, 8)
	for _, a := range actors {
		if strings.Contains(a.ClassPath, "TimedBomb.TimedBomb_C") {
			timedBomb[a.ActorNetGUID] = true
		}
	}
	progress := make([]replay.SpikeProgressPoint, 0, 512)
	defuserByRound := make(map[int]int, len(rounds))
	if len(bombDest) == 0 && len(timedBomb) == 0 {
		return progress, defuserByRound
	}

	rows := make([]*FieldRow, 0, 4096)
	for i := range fields {
		f := &fields[i]
		if f.FieldName != "HighestProgress" && f.FieldName != "DefuseProgress" && f.FieldName != "CurrentDefuser" {
			continue
		}
		if !bombDest[f.ActorNetGUID] && !timedBomb[f.ActorNetGUID] {
			continue
		}
		rows = append(rows, f)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TimeMs < rows[j].TimeMs })

	var curDefuser *int
	lastRound := -1
	lastPlant := -1.0
	lastDefuse := -1.0
	clamp := func(v float64) float64 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	for _, f := range rows {
		rIdx := roundIndexForTime(rounds, f.TimeMs)
		if rIdx != lastRound {
			lastRound = rIdx
			lastPlant = -1
			lastDefuse = -1
		}
		switch f.FieldName {
		case "CurrentDefuser":
			v, ok := fieldInt(f)
			if !ok || v == 0 {
				curDefuser = nil
				continue
			}
			if s, ok := pawnToSlot[v]; ok {
				s := s
				curDefuser = &s
				defuserByRound[rIdx] = s
			} else {
				curDefuser = nil
			}
		case "HighestProgress":
			if !bombDest[f.ActorNetGUID] {
				continue
			}
			v, ok := fieldFloat(f)
			if !ok {
				continue
			}
			// vlrr compares the unrounded progress against the last emit.
			raw := clamp(v / 4.0)
			if math.Abs(raw-lastPlant) < 0.03 && raw != 0 && raw < 0.99 {
				continue
			}
			lastPlant = raw
			progress = append(progress, replay.SpikeProgressPoint{
				T: f.TimeMs, Kind: "plant", Slot: carrierSlotAt(carrier, f.TimeMs), Progress: math.Round(raw*1000) / 1000,
			})
		case "DefuseProgress":
			if !timedBomb[f.ActorNetGUID] {
				continue
			}
			v, ok := fieldFloat(f)
			if !ok {
				continue
			}
			raw := clamp(v / 7.0)
			if math.Abs(raw-lastDefuse) < 0.03 && raw != 0 && raw < 0.99 {
				continue
			}
			lastDefuse = raw
			progress = append(progress, replay.SpikeProgressPoint{
				T: f.TimeMs, Kind: "defuse", Slot: curDefuser, Progress: math.Round(raw*1000) / 1000,
			})
		}
	}
	sort.SliceStable(progress, func(i, j int) bool { return progress[i].T < progress[j].T })
	return progress, defuserByRound
}

// timedBombPlantPositions returns every TimedBomb open position, used to
// resolve a round's exact plant position (spikePlanted carries no position).
func timedBombPlantPositions(actors []ActorRow) []struct {
	t   int64
	pos []float64
} {
	var out []struct {
		t   int64
		pos []float64
	}
	for _, a := range actors {
		if a.Event != "open" || !strings.Contains(a.ClassPath, "TimedBomb.TimedBomb_C") {
			continue
		}
		if a.SpawnX == nil || a.SpawnY == nil || a.SpawnZ == nil {
			continue
		}
		out = append(out, struct {
			t   int64
			pos []float64
		}{a.TimeMs, []float64{float64(*a.SpawnX), float64(*a.SpawnY), float64(*a.SpawnZ)}})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].t < out[j].t })
	return out
}

// plantPositionNear picks the TimedBomb open closest to plantMs within the
// round window (vlrr's candidate rule).
func plantPositionNear(opens []struct {
	t   int64
	pos []float64
}, resetMs, endMs, plantMs int64) []float64 {
	var best []float64
	bestDelta := int64(math.MaxInt64)
	for _, o := range opens {
		if o.t < resetMs || o.t > endMs {
			continue
		}
		d := o.t - plantMs
		if d < 0 {
			d = -d
		}
		if d < bestDelta {
			bestDelta = d
			best = o.pos
		}
	}
	return best
}

// inferPlantSite ports vlrr's _infer_site: nearest A/B/C callout to the plant
// position, then the PlantedAtSite enum value.
func inferPlantSite(meta *assets.Metadata, mapURL string, siteNum *int64, pos []float64) *string {
	siteLetters := map[int64]string{0: "A", 1: "B", 2: "C"}
	if len(pos) >= 2 && meta != nil {
		if mp, ok := meta.MapsByUrl[mapURL]; ok && len(mp.Callouts) > 0 {
			best := ""
			bestDist := math.MaxFloat64
			for _, c := range mp.Callouts {
				if c.SuperRegionName != "A" && c.SuperRegionName != "B" && c.SuperRegionName != "C" {
					continue
				}
				dx := c.X - pos[0]
				dy := c.Y - pos[1]
				d := dx*dx + dy*dy
				if d < bestDist {
					bestDist = d
					best = c.SuperRegionName
				}
			}
			if best != "" {
				s := best
				return &s
			}
		}
	}
	if siteNum != nil {
		if s, ok := siteLetters[*siteNum]; ok {
			sc := s
			return &sc
		}
	}
	if siteNum == nil && len(pos) >= 2 {
		s := "A"
		return &s
	}
	return nil
}

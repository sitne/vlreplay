package vrf

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/replay"
)

type rawRound struct {
	resetMs      *int64
	startMs      *int64
	buyEndMs     *int64
	postRoundMs  *int64
	sideSwitchMs *int64
	roundNumber  *int
	plantMs      *int64
	defuseMs     *int64
	explodeMs    *int64
	plantSite    *int64
	winningTeam  string
	winningRole  string
	result       string
}

// extractRounds ports vlrr's extract_rounds.build + _build_rounds. The spike
// plant/defuse/explode times come from events.parquet; the plant position comes
// from the TimedBomb actor opened nearest to the plant; the site is inferred
// from map callouts before falling back to the PlantedAtSite enum.
func extractRounds(
	fields []FieldRow,
	events []EventRow,
	actors []ActorRow,
	durationMs int64,
	meta *assets.Metadata,
	mapURL string,
) ([]replay.Round, string) {
	var raw []*rawRound
	type rrEntry struct {
		roundNum    *int
		winningTeam string
		winningRole string
		result      string
	}
	results := make(map[int]*rrEntry)

	for i := range fields {
		f := &fields[i]
		switch {
		case f.FieldName == "MulticastSetPhase.NewPhase" && f.ValueI64 != nil:
			phase := *f.ValueI64
			if phase < 2 || phase > 6 {
				continue
			}
			if len(raw) == 0 {
				raw = append(raw, &rawRound{})
			} else if phase == 2 {
				// A phase 2 that repeats the current round's reset is the same
				// round re-announced: the export can carry duplicate rows, and
				// a second round with an identical reset would end up
				// zero-length, which replay.Validate rejects for the whole
				// bundle.
				cur := raw[len(raw)-1]
				if cur.resetMs == nil || *cur.resetMs != f.TimeMs {
					raw = append(raw, &rawRound{})
				}
			}
			cur := raw[len(raw)-1]
			t := f.TimeMs
			switch phase {
			case 2:
				if cur.resetMs == nil {
					cur.resetMs = &t
				}
			case 3:
				if cur.startMs == nil {
					cur.startMs = &t
				}
			case 4:
				if cur.buyEndMs == nil {
					cur.buyEndMs = &t
				}
			case 5:
				// Ignore pre-buy phase-5 blips (e.g. warmup/timeout) so
				// postRoundMs always reflects the transition after buyEndMs.
				if cur.buyEndMs != nil && t >= *cur.buyEndMs {
					if cur.postRoundMs == nil || *cur.postRoundMs < *cur.buyEndMs {
						cur.postRoundMs = &t
					}
				}
			case 6:
				if cur.sideSwitchMs == nil {
					cur.sideSwitchMs = &t
				}
			}
		case f.FieldName == "PlantedAtSite" && f.ValueI64 != nil:
			// The PlantedAtSite enum is only a fallback for the site: the
			// authoritative answer is the plant position vs map callouts.
			rIdx := placeRawRound(raw, f.TimeMs)
			if rIdx >= 0 && raw[rIdx].plantSite == nil {
				v := *f.ValueI64
				raw[rIdx].plantSite = &v
			}
		case strings.HasPrefix(f.FieldName, "RoundResults["):
			rest := strings.TrimPrefix(f.FieldName, "RoundResults[")
			idxStr, member, ok := strings.Cut(rest, "].")
			if !ok {
				continue
			}
			idx, err := strconv.Atoi(idxStr)
			if err != nil {
				continue
			}
			ent := results[idx]
			if ent == nil {
				ent = &rrEntry{}
				results[idx] = ent
			}
			switch member {
			case "RoundNumber":
				if f.ValueI64 != nil {
					n := int(*f.ValueI64)
					ent.roundNum = &n
				}
			case "WinningTeam":
				if f.ValueStr != nil {
					ent.winningTeam = *f.ValueStr
				}
			case "WinningTeamRole":
				if f.ValueStr != nil {
					ent.winningRole = *f.ValueStr
				}
			case "RoundResult":
				if f.ValueStr != nil {
					ent.result = *f.ValueStr
				}
			}
		}
	}

	// Drop trailing unstarted round (final side switch reset).
	if len(raw) > 0 && raw[len(raw)-1].startMs == nil && raw[len(raw)-1].buyEndMs == nil {
		raw = raw[:len(raw)-1]
	}
	if len(raw) == 0 {
		return nil, ""
	}

	opens := make([]int64, len(raw))
	for i, r := range raw {
		opens[i] = firstNonNilTime(r.resetMs, r.startMs, r.buyEndMs, r.postRoundMs)
	}
	placeRound := func(t int64) int {
		idx := sort.Search(len(opens), func(i int) bool { return opens[i] > t }) - 1
		return idx
	}

	for _, ev := range events {
		idx := placeRound(ev.Time1)
		if idx < 0 {
			continue
		}
		t := ev.Time1
		switch ev.Group {
		case "roundStarted":
			if ev.Word0 != nil && raw[idx].roundNumber == nil {
				n := int(*ev.Word0)
				raw[idx].roundNumber = &n
			}
		case "spikePlanted":
			if raw[idx].plantMs == nil {
				raw[idx].plantMs = &t
			}
		case "spikeDefused":
			if raw[idx].defuseMs == nil {
				raw[idx].defuseMs = &t
			}
		case "spikeExploded":
			if raw[idx].explodeMs == nil {
				raw[idx].explodeMs = &t
			}
		}
	}

	byNum := make(map[int]*rrEntry, len(results))
	for _, ent := range results {
		if ent.roundNum != nil {
			byNum[*ent.roundNum] = ent
		}
	}

	plantOpens := timedBombPlantPositions(actors)
	out := make([]replay.Round, 0, len(raw))
	scoreDef, scoreAtk := 0, 0
	attackerStart := "attacker"
	for i, r := range raw {
		resetMs := opens[i]
		startMs := resetMs
		if r.startMs != nil {
			startMs = *r.startMs
		}
		buyEndMs := startMs
		if r.buyEndMs != nil {
			buyEndMs = *r.buyEndMs
		}
		// vlrr's last-round rule: max(manifest duration, post-round + 7 s).
		var endMs int64
		if i+1 < len(raw) {
			endMs = opens[i+1]
		} else {
			tail := buyEndMs
			if r.postRoundMs != nil {
				tail = *r.postRoundMs
			}
			endMs = tail + 7000
			if durationMs > endMs {
				endMs = durationMs
			}
		}
		roundNum := i
		if r.roundNumber != nil {
			roundNum = *r.roundNumber
		}
		if endMs <= resetMs {
			// No round may be zero-length: checkRoundTiming refuses it and the
			// bundle never loads. A duplicate reset (above) or an export that
			// lost its next phase still has to yield a usable round.
			endMs = resetMs + 1
		}

		// vlrr flags the round that CONTAINS the phase-6 side switch, and flips
		// the attacker mapping for the following rounds.
		sideSwitch := r.sideSwitchMs != nil
		if i > 0 && raw[i-1].sideSwitchMs != nil {
			if attackerStart == "attacker" {
				attackerStart = "defender"
			} else {
				attackerStart = "attacker"
			}
		}

		var winSide, resStr *string
		if ent := byNum[roundNum]; ent != nil {
			if ent.winningRole != "" {
				w := strings.ToLower(ent.winningRole)
				winSide = &w
				if (w == "attacker" && attackerStart == "attacker") || (w == "defender" && attackerStart == "defender") {
					scoreAtk++
				} else {
					scoreDef++
				}
			}
			if ent.result != "" {
				rs := ent.result
				resStr = &rs
			}
		}

		postRoundMs := r.postRoundMs
		if postRoundMs != nil && *postRoundMs < buyEndMs {
			postRoundMs = nil
		}

		var plantPos []float64
		var plantSite *string
		if r.plantMs != nil {
			plantPos = plantPositionNear(plantOpens, resetMs, endMs, *r.plantMs)
			plantSite = inferPlantSite(meta, mapURL, r.plantSite, plantPos)
		}

		out = append(out, replay.Round{
			Index:              i,
			RoundNumber:        roundNum,
			ResetMs:            resetMs,
			StartMs:            startMs,
			BuyEndMs:           buyEndMs,
			PostRoundMs:        postRoundMs,
			EndMs:              endMs,
			SideSwitch:         sideSwitch,
			AttackerStartTeam:  attackerStart,
			PlantMs:            r.plantMs,
			DefuseMs:           r.defuseMs,
			ExplodeMs:          r.explodeMs,
			PlantSite:          plantSite,
			PlantPos:           plantPos,
			WinningSide:        winSide,
			Result:             resStr,
			ScoreDefenderStart: scoreDef,
			ScoreAttackerStart: scoreAtk,
			MovementFile:       fmt.Sprintf("rounds/r%02d.bin", i),
		})
	}
	// Infer round-0 attacking raw team ("Red"/"Blue") from RoundResults if available.
	r0AttackerRaw := "Red"
	for _, r := range out {
		if ent := byNum[r.RoundNumber]; ent != nil && ent.winningTeam != "" && ent.winningRole != "" {
			winTeam := ent.winningTeam
			if strings.EqualFold(winTeam, "Red") {
				winTeam = "Red"
			} else if strings.EqualFold(winTeam, "Blue") {
				winTeam = "Blue"
			} else {
				continue
			}
			otherTeam := "Blue"
			if winTeam == "Blue" {
				otherTeam = "Red"
			}
			rAtkRaw := otherTeam
			if strings.EqualFold(ent.winningRole, "attacker") {
				rAtkRaw = winTeam
			}
			if r.AttackerStartTeam == "attacker" {
				r0AttackerRaw = rAtkRaw
			} else {
				if rAtkRaw == "Red" {
					r0AttackerRaw = "Blue"
				} else {
					r0AttackerRaw = "Red"
				}
			}
			break
		}
	}
	return out, r0AttackerRaw
}

// placeRawRound returns the index of the round whose window contains t.
func placeRawRound(raw []*rawRound, t int64) int {
	if len(raw) == 0 {
		return -1
	}
	opens := make([]int64, len(raw))
	for i, r := range raw {
		opens[i] = firstNonNilTime(r.resetMs, r.startMs, r.buyEndMs, r.postRoundMs)
	}
	return sort.Search(len(opens), func(i int) bool { return opens[i] > t }) - 1
}

func firstNonNilTime(vals ...*int64) int64 {
	for _, v := range vals {
		if v != nil {
			return *v
		}
	}
	return 0
}

// roundIndexForTime returns the index of the round whose reset is the latest at
// or before tMs.
func roundIndexForTime(rounds []replay.Round, tMs int64) int {
	idx := sort.Search(len(rounds), func(i int) bool { return rounds[i].ResetMs > tMs }) - 1
	if idx < 0 {
		return 0
	}
	return idx
}

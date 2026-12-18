package decision2

import (
	"math"
	"sort"
)

// VALORANT round timing constants mirrored from RoundSeek's scanner.
const (
	ValorantBuyPhaseSec  = 30.0
	ValorantPistolBuySec = 45.0
	ValorantCombatSec    = 100.0

	// DefaultMinConfidence filters score observations in round building.
	DefaultMinConfidence = 0.65
	// DefaultMinTimerConfidence filters timer-based boundary predictions.
	DefaultMinTimerConfidence = 0.65
	// DefaultTargetPreBarrierSec is the ideal anchor before barrier drop.
	DefaultTargetPreBarrierSec = 2.0

	minPhaseConfidenceForPrediction = 0.60
)

// RoundSegment is one inferred round anchored near the end of buy phase.
type RoundSegment struct {
	MapIndex     int      `json:"map_index"`
	RoundNumber  int      `json:"round_number"`
	LeftScore    int      `json:"left_score"`
	RightScore   int      `json:"right_score"`
	StartSec     float64  `json:"start_sec"`
	EndSec       *float64 `json:"end_sec"`
	DurationSec  *float64 `json:"duration_sec"`
	SpikePlanted bool     `json:"spike_planted"`
	Confidence   float64  `json:"confidence"`
}

// PredictBuyEndSec back-calculates the timestamp when the buy phase has
// targetPreBarrierSec left, or false when the observation cannot place it.
func PredictBuyEndSec(obs FrameDecision, targetPreBarrierSec float64, minTimerConf float64) (float64, bool) {
	if !obs.IsLiveMatch || obs.SpikePlanted || obs.TimerSec == nil ||
		obs.TimerConfidence < minTimerConf || obs.PhaseConfidence < minPhaseConfidenceForPrediction {
		return 0, false
	}
	timer := *obs.TimerSec
	if obs.Phase == PhaseBuy && timer >= 0 && timer <= int(ValorantPistolBuySec) {
		return roundTo(math.Max(0, obs.TimestampSec+float64(timer)-targetPreBarrierSec), 2), true
	}
	if obs.Phase == PhaseCombat && timer >= 0 && timer <= int(ValorantCombatSec) {
		elapsed := ValorantCombatSec - float64(timer)
		return roundTo(math.Max(0, obs.TimestampSec-elapsed-targetPreBarrierSec), 2), true
	}
	return 0, false
}

type scoreBucket struct {
	mapIndex     int
	roundNumber  int
	leftScore    int
	rightScore   int
	observations []FrameDecision
}

func isValidScoreObservation(obs FrameDecision, minConfidence float64) bool {
	if !obs.IsLiveMatch || obs.Phase == PhaseTimeoutOrReplay || obs.ScoreConfidence() < minConfidence {
		return false
	}
	_, ok := obs.TotalScore()
	return ok
}

// BuildRoundsFromObservations constructs monotonic, multi-map round segments
// from HUD observations using RoundSeek's timer and score heuristics.
func BuildRoundsFromObservations(observations []FrameDecision, durationSec float64, minConfidence float64) []RoundSegment {
	valid := make([]FrameDecision, 0, len(observations))
	for _, obs := range observations {
		if isValidScoreObservation(obs, minConfidence) {
			valid = append(valid, obs)
		}
	}
	if len(valid) == 0 {
		return []RoundSegment{}
	}
	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].TimestampSec < valid[j].TimestampSec
	})

	buckets := make([]scoreBucket, 0)
	mapIndex := 1
	previousTotal := -1
	for _, obs := range valid {
		left, right := *obs.LeftScore, *obs.RightScore
		total := left + right
		if previousTotal >= 12 && total == 0 {
			mapIndex++
			previousTotal = -1
		}
		if total < previousTotal {
			continue
		}
		if previousTotal >= 0 && total-previousTotal > 4 {
			continue
		}
		if total > previousTotal {
			buckets = append(buckets, scoreBucket{
				mapIndex:     mapIndex,
				roundNumber:  total + 1,
				leftScore:    left,
				rightScore:   right,
				observations: []FrameDecision{obs},
			})
			previousTotal = total
			continue
		}
		if len(buckets) > 0 && buckets[len(buckets)-1].mapIndex == mapIndex {
			buckets[len(buckets)-1].observations = append(buckets[len(buckets)-1].observations, obs)
		}
	}

	rounds := make([]RoundSegment, 0, len(buckets))
	var lastBucketObservations []FrameDecision
	for _, bucket := range buckets {
		obsList := bucket.observations
		hasPreviousRound := len(rounds) > 0 && rounds[len(rounds)-1].MapIndex == bucket.mapIndex
		if hasPreviousRound {
			prevStart := rounds[len(rounds)-1].StartSec
			filtered := make([]FrameDecision, 0, len(obsList))
			for _, obs := range obsList {
				pred, ok := PredictBuyEndSec(obs, DefaultTargetPreBarrierSec, DefaultMinTimerConfidence)
				if ok && pred < prevStart+15.0 {
					continue
				}
				filtered = append(filtered, obs)
			}
			if len(filtered) == 0 {
				continue
			}
			obsList = filtered
		}

		spikePlanted := false
		bestConfidence := 0.0
		for i, obs := range obsList {
			spikePlanted = spikePlanted || obs.SpikePlanted
			confidence := math.Min(obs.LiveProb, obs.ScoreConfidence())
			if i == 0 || confidence > bestConfidence {
				bestConfidence = confidence
			}
		}

		repObs := obsList[0]
		startSec := 0.0
		foundTimer := false
		bestDistance := math.Inf(1)
		for _, obs := range obsList {
			pred, ok := PredictBuyEndSec(obs, DefaultTargetPreBarrierSec, DefaultMinTimerConfidence)
			if !ok {
				continue
			}
			distance := math.Abs(obs.TimestampSec - pred)
			if distance < bestDistance {
				bestDistance = distance
				startSec = pred
				repObs = obs
				foundTimer = true
			}
		}
		if !foundTimer {
			for _, obs := range obsList {
				if obs.Phase != PhasePostRound && obs.Phase != PhaseTimeoutOrReplay {
					repObs = obs
					break
				}
			}
			startSec = repObs.TimestampSec
		}
		startSec = roundTo(math.Max(0, math.Min(durationSec, startSec)), 2)

		if len(rounds) > 0 && rounds[len(rounds)-1].MapIndex == bucket.mapIndex {
			last := &rounds[len(rounds)-1]
			if startSec < last.StartSec+15.0 {
				fallbackObs := obsList[0]
				for _, obs := range obsList {
					if obs.Phase != PhasePostRound && obs.Phase != PhaseTimeoutOrReplay {
						fallbackObs = obs
						break
					}
				}
				startSec = roundTo(math.Max(last.StartSec+15.0, fallbackObs.TimestampSec), 2)
				startSec = math.Min(durationSec, startSec)
			}
			last.EndSec = floatPtr(startSec)
			last.DurationSec = floatPtr(roundTo(math.Max(0, startSec-last.StartSec), 2))
		} else if len(rounds) > 0 && rounds[len(rounds)-1].MapIndex != bucket.mapIndex {
			last := &rounds[len(rounds)-1]
			previousLast := lastBucketObservations[len(lastBucketObservations)-1].TimestampSec
			prevEnd := roundTo(math.Min(startSec, math.Max(last.StartSec+30.0, previousLast+15.0)), 2)
			last.EndSec = floatPtr(prevEnd)
			last.DurationSec = floatPtr(roundTo(math.Max(0, prevEnd-last.StartSec), 2))
		}

		rounds = append(rounds, RoundSegment{
			MapIndex:     bucket.mapIndex,
			RoundNumber:  bucket.roundNumber,
			LeftScore:    bucket.leftScore,
			RightScore:   bucket.rightScore,
			StartSec:     startSec,
			SpikePlanted: spikePlanted,
			Confidence:   roundTo(bestConfidence, 4),
		})
		lastBucketObservations = bucket.observations
	}

	if len(rounds) > 0 {
		last := &rounds[len(rounds)-1]
		lastLive := valid[len(valid)-1].TimestampSec
		finalEnd := roundTo(math.Min(durationSec, math.Max(last.StartSec+30.0, lastLive+15.0)), 2)
		last.EndSec = floatPtr(finalEnd)
		last.DurationSec = floatPtr(roundTo(math.Max(0, finalEnd-last.StartSec), 2))
	}
	return rounds
}

func floatPtr(value float64) *float64 {
	return &value
}

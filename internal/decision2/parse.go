package decision2

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// LiveMatchThreshold is the noul probability at or above which a frame is live.
	LiveMatchThreshold = 0.5
	// SpikePlantedThreshold is the noul probability at or above which the Spike is planted.
	SpikePlantedThreshold = 0.55
	// InputPricePerMillionUSD is the Decision 2 input price in USD per million tokens.
	InputPricePerMillionUSD = 0.10

	PhaseBuy             = "buy_phase"
	PhaseCombat          = "combat"
	PhasePostRound       = "post_round"
	PhaseTimeoutOrReplay = "timeout_or_replay"
	PhaseNonMatch        = "non_match"

	maxScoreChoice = 18
)

// FrameDecision is the parsed Decision 2 reading for one HUD frame.
type FrameDecision struct {
	TimestampSec         float64 `json:"timestamp_sec"`
	IsLiveMatch          bool    `json:"is_live_match"`
	LiveProb             float64 `json:"live_prob"`
	Phase                string  `json:"phase"`
	PhaseConfidence      float64 `json:"phase_confidence"`
	LeftScore            *int    `json:"left_score"`
	RightScore           *int    `json:"right_score"`
	LeftScoreConfidence  float64 `json:"left_score_confidence"`
	RightScoreConfidence float64 `json:"right_score_confidence"`
	SpikePlanted         bool    `json:"spike_planted"`
	SpikePlantedProb     float64 `json:"spike_planted_prob"`
	TimerSec             *int    `json:"timer_sec"`
	TimerConfidence      float64 `json:"timer_confidence"`
	LatencyMs            float64 `json:"latency_ms"`
	InputTokens          int     `json:"input_tokens"`
	CostUSD              float64 `json:"cost_usd"`
}

// TotalScore returns the combined round score when both side scores are known.
func (d FrameDecision) TotalScore() (int, bool) {
	if d.LeftScore == nil || d.RightScore == nil {
		return 0, false
	}
	return *d.LeftScore + *d.RightScore, true
}

// ScoreConfidence returns the weaker of the two score confidences.
func (d FrameDecision) ScoreConfidence() float64 {
	return math.Min(d.LeftScoreConfidence, d.RightScoreConfidence)
}

// EstimateCostUSD prices input tokens at $0.10 per million, rounded to six places.
func EstimateCostUSD(totalInputTokens int) float64 {
	if totalInputTokens <= 0 {
		return 0
	}
	return roundTo(float64(totalInputTokens)/1_000_000.0*InputPricePerMillionUSD, 6)
}

type flexFloat float64

func (f *flexFloat) UnmarshalJSON(data []byte) error {
	*f = flexFloat(toFloat(data))
	return nil
}

type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err == nil {
		*s = flexString(value)
	}
	return nil
}

type flexInt int

func (n *flexInt) UnmarshalJSON(data []byte) error {
	value := toFloat(data)
	if value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		*n = 0
		return nil
	}
	const maxReportedTokens = 1<<31 - 1
	if value > maxReportedTokens {
		value = maxReportedTokens
	}
	*n = flexInt(int(value))
	return nil
}

func toFloat(data []byte) float64 {
	text := strings.TrimSpace(string(data))
	if text == "" || text == "null" {
		return 0
	}
	if strings.HasPrefix(text, `"`) {
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return 0
		}
		text = strings.TrimSpace(value)
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	return value
}

type answerFields struct {
	Noul       flexFloat  `json:"noul"`
	Choice     flexString `json:"choice"`
	Confidence flexFloat  `json:"confidence"`
}

func decodeAnswer(answers map[string]json.RawMessage, key string) answerFields {
	var answer answerFields
	if raw, ok := answers[key]; ok {
		_ = json.Unmarshal(raw, &answer)
	}
	return answer
}

func parseDecisionResponse(raw []byte, timestampSec float64) (FrameDecision, error) {
	var envelope struct {
		Answers json.RawMessage `json:"answers"`
		Usage   json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return FrameDecision{}, fmt.Errorf("invalid response JSON: %w", err)
	}
	var answers map[string]json.RawMessage
	_ = json.Unmarshal(envelope.Answers, &answers)
	var usage struct {
		TotalInputTokens flexInt `json:"total_input_tokens"`
	}
	_ = json.Unmarshal(envelope.Usage, &usage)
	inputTokens := int(usage.TotalInputTokens)

	liveAnswer := decodeAnswer(answers, "is_live_match")
	liveProb := float64(liveAnswer.Noul)
	isLive := liveProb >= LiveMatchThreshold

	phaseAnswer := decodeAnswer(answers, "phase")
	phase := string(phaseAnswer.Choice)
	if !isValidPhase(phase) {
		phase = PhaseNonMatch
	}
	phaseConfidence := float64(phaseAnswer.Confidence)

	leftAnswer := decodeAnswer(answers, "left_score")
	rightAnswer := decodeAnswer(answers, "right_score")
	leftScore := parseScoreChoice(string(leftAnswer.Choice))
	rightScore := parseScoreChoice(string(rightAnswer.Choice))
	leftConfidence := float64(leftAnswer.Confidence)
	rightConfidence := float64(rightAnswer.Confidence)

	spikeAnswer := decodeAnswer(answers, "spike_planted")
	spikeProb := float64(spikeAnswer.Noul)
	spikePlanted := spikeProb >= SpikePlantedThreshold

	var timerSec *int
	timerConfidence := 0.0
	if isLive && !spikePlanted && (phase == PhaseBuy || phase == PhaseCombat) {
		minAnswer := decodeAnswer(answers, "timer_min")
		tensAnswer := decodeAnswer(answers, "timer_tens")
		onesAnswer := decodeAnswer(answers, "timer_ones")
		minutes, okMin := parseChoiceInt(string(minAnswer.Choice), "m_", 0, 1)
		tens, okTens := parseChoiceInt(string(tensAnswer.Choice), "d_", 0, 5)
		ones, okOnes := parseChoiceInt(string(onesAnswer.Choice), "d_", 0, 9)
		if okMin && okTens && okOnes {
			candidate := minutes*60 + tens*10 + ones
			maxValid := int(ValorantCombatSec)
			if phase == PhaseBuy {
				maxValid = int(ValorantPistolBuySec)
			}
			if candidate >= 0 && candidate <= maxValid {
				timerSec = intPtr(candidate)
				timerConfidence = roundTo(math.Min(
					float64(minAnswer.Confidence),
					math.Min(float64(tensAnswer.Confidence), float64(onesAnswer.Confidence)),
				), 4)
			}
		}
	}

	if !isLive {
		phase = PhaseNonMatch
		leftScore = nil
		rightScore = nil
		spikePlanted = false
		timerSec = nil
		timerConfidence = 0
	}

	return FrameDecision{
		TimestampSec:         roundTo(timestampSec, 2),
		IsLiveMatch:          isLive,
		LiveProb:             roundTo(liveProb, 4),
		Phase:                phase,
		PhaseConfidence:      roundTo(phaseConfidence, 4),
		LeftScore:            leftScore,
		RightScore:           rightScore,
		LeftScoreConfidence:  roundTo(leftConfidence, 4),
		RightScoreConfidence: roundTo(rightConfidence, 4),
		SpikePlanted:         spikePlanted,
		SpikePlantedProb:     roundTo(spikeProb, 4),
		TimerSec:             timerSec,
		TimerConfidence:      timerConfidence,
		InputTokens:          inputTokens,
		CostUSD:              EstimateCostUSD(inputTokens),
	}, nil
}

func isValidPhase(phase string) bool {
	switch phase {
	case PhaseBuy, PhaseCombat, PhasePostRound, PhaseTimeoutOrReplay, PhaseNonMatch:
		return true
	default:
		return false
	}
}

func parseScoreChoice(choice string) *int {
	score, ok := parseChoiceInt(choice, "s_", 0, maxScoreChoice)
	if !ok {
		return nil
	}
	return &score
}

func parseChoiceInt(choice, prefix string, minimum, maximum int) (int, bool) {
	choice = strings.TrimSpace(choice)
	if !strings.HasPrefix(choice, prefix) {
		return 0, false
	}
	digits := strings.TrimSpace(strings.TrimPrefix(choice, prefix))
	if digits == "" {
		return 0, false
	}
	value, err := strconv.Atoi(digits)
	if err != nil || value < minimum || value > maximum {
		return 0, false
	}
	return value, true
}

func roundTo(value float64, places int) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return value
	}
	scale := math.Pow10(places)
	return math.Round(value*scale) / scale
}

func intPtr(value int) *int {
	return &value
}

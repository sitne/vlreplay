package decision2

import "fmt"

const (
	questionTypeNoul   = "noul"
	questionTypeChoice = "choice"
)

// Question is one entry in a Decision 2 parallel question batch.
type Question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria,omitempty"`
}

// BuildValorantQuestions returns the eight-question HUD batch from RoundSeek.
func BuildValorantQuestions() map[string]Question {
	scoreCriteria := make(map[string]string, 20)
	for i := 0; i <= 18; i++ {
		scoreCriteria[fmt.Sprintf("s_%02d", i)] = fmt.Sprintf(
			"The team's numeric score displayed in the top HUD is exactly %d.", i,
		)
	}
	scoreCriteria["unknown"] = "Score is not visible, occluded, blurred, or this frame is not a live VALORANT match HUD."

	timerMinCriteria := map[string]string{
		"m_0": "The minutes digit of the central round timer is 0 (e.g. 0:28, 0:45, 0:04), " +
			"or a sub-minute countdown without a colon/minute digit (e.g. 28, 04).",
		"m_1": "The minutes digit of the central round timer is 1 (e.g. 1:40 down to 1:00).",
		"unknown": "No numeric round clock is visible (e.g. Spike icon is shown, post-round banner, " +
			"timeout, occluded, or not a live match HUD).",
	}

	timerTensCriteria := make(map[string]string, 7)
	for i := 0; i < 6; i++ {
		timerTensCriteria[fmt.Sprintf("d_%d", i)] = fmt.Sprintf(
			"The tens-of-seconds digit (first digit after the colon) of the central round timer is %d.", i,
		)
	}
	timerTensCriteria["unknown"] = "No numeric round clock is visible (Spike icon, post-round banner, timeout, or unreadable)."

	timerOnesCriteria := make(map[string]string, 11)
	for i := 0; i < 10; i++ {
		timerOnesCriteria[fmt.Sprintf("d_%d", i)] = fmt.Sprintf(
			"The ones-of-seconds digit (last digit) of the central round timer is %d.", i,
		)
	}
	timerOnesCriteria["unknown"] = "No numeric round clock is visible (Spike icon, post-round banner, timeout, or unreadable)."

	return map[string]Question{
		"is_live_match": {
			Type: questionTypeNoul,
			Instructions: "Does this cropped top-center frame show a live VALORANT match HUD " +
				"(both team scores and round timer/spike icon in the top scoreboard)?",
			Criteria: map[string]string{
				"true_description": "Active VALORANT gameplay or buy phase HUD with visible team scores " +
					"and central round timer or spike icon.",
				"false_description": "Broadcast desk, player cams, map veto, scoreboard-only intermission, " +
					"YouTube ad, loading screen, or watch-party facecam without live HUD.",
			},
		},
		"phase": {
			Type:         questionTypeChoice,
			Instructions: "Classify the current VALORANT round phase visible in the top HUD.",
			Criteria: map[string]string{
				"buy_phase": "Pre-round buy phase: green/teal buy-phase banner or 0:30-0:01 countdown " +
					"before barriers drop, or round number announcement at start of round.",
				"combat": "Active round combat: standard white/red round timer counting down " +
					"(e.g. 1:40 down to 0:00) or spike planted red pulsing icon.",
				"post_round": "End-of-round banner (e.g. CLUTCH, FLAWLESS, THRIFTY, ROUND WON/LOST) " +
					"or brief transition immediately after round resolution.",
				"timeout_or_replay": "Tactical timeout banner, tech pause, or instant replay overlay/border.",
				"non_match":         "Not a live match HUD (intermission, desk, ad, lobby, or blank screen).",
			},
		},
		"left_score": {
			Type:         questionTypeChoice,
			Instructions: "Read the LEFT team's round score number in the VALORANT top scoreboard.",
			Criteria:     scoreCriteria,
		},
		"right_score": {
			Type:         questionTypeChoice,
			Instructions: "Read the RIGHT team's round score number in the VALORANT top scoreboard.",
			Criteria:     scoreCriteria,
		},
		"spike_planted": {
			Type: questionTypeNoul,
			Instructions: "Is the Spike currently planted (central timer replaced by the red pulsing " +
				"Spike icon in the top HUD)?",
			Criteria: map[string]string{
				"true_description":  "Red Spike icon is displayed in the top-center timer slot.",
				"false_description": "Numeric round clock is shown or no live HUD is visible.",
			},
		},
		"timer_min": {
			Type:         questionTypeChoice,
			Instructions: "Read the minutes digit (before the colon) of the central VALORANT round clock.",
			Criteria:     timerMinCriteria,
		},
		"timer_tens": {
			Type:         questionTypeChoice,
			Instructions: "Read the tens-of-seconds digit (first digit after the colon) of the central VALORANT round clock.",
			Criteria:     timerTensCriteria,
		},
		"timer_ones": {
			Type:         questionTypeChoice,
			Instructions: "Read the ones-of-seconds digit (last digit) of the central VALORANT round clock.",
			Criteria:     timerOnesCriteria,
		},
	}
}

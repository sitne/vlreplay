package vodpipeline

import (
	"context"
	"strconv"
	"testing"

	"github.com/sitne/vlreplay/internal/rounds"
)

// scoreHUD builds a synthetic broadcast with one round per score pair: a short
// pre-round, a 0:30 buy, a 1:40 live countdown, a countdown to 0:00 and three
// result frames carrying the pair. Scores are the score after each round.
func scoreHUD(scores [][2]int) []ocrFrame {
	var frames []ocrFrame
	add := func(count int, frame ocrFrame) {
		for i := 0; i < count; i++ {
			frames = append(frames, frame)
		}
	}
	add(3, good("0:00", "0", "0"))
	atk, def := 0, 0
	for _, score := range scores {
		atkText, defText := strconv.Itoa(atk), strconv.Itoa(def)
		add(4, good("0:30", atkText, defText))
		add(3, good("1:40", atkText, defText))
		add(1, good("0:03", atkText, defText))
		add(1, good("0:02", atkText, defText))
		add(1, good("0:01", atkText, defText))
		add(1, good("0:00", atkText, defText))
		atk, def = score[0], score[1]
		add(3, good("0:00", strconv.Itoa(atk), strconv.Itoa(def)))
	}
	return frames
}

// scoreList is the score after every round when the attacker wins them all.
func scoreList(rounds int) [][2]int {
	scores := make([][2]int, rounds)
	for i := range scores {
		scores[i] = [2]int{i + 1, 0}
	}
	return scores
}

// closeMapScores is a 24-round map that ends 13-11: both sides win rounds, so
// the deciding score is not the attacker's clean sweep.
func closeMapScores() [][2]int {
	scores := make([][2]int, 0, 24)
	atk, def := 0, 0
	for i := 0; i < 22; i++ {
		if i%2 == 0 {
			atk++
		} else {
			def++
		}
		scores = append(scores, [2]int{atk, def})
	}
	return append(scores, [2]int{atk + 1, def}, [2]int{atk + 2, def})
}

// TestClockText pins the warning clock: minutes and seconds under an hour, and
// hours once the stop passes one.
func TestClockText(t *testing.T) {
	cases := []struct {
		sec  float64
		want string
	}{
		{0, "00:00"},
		{91, "01:31"},
		{3529, "58:49"},
		{4733, "1:18:53"},
		{-5, "00:00"},
	}
	for _, tc := range cases {
		if got := clockText(tc.sec); got != tc.want {
			t.Errorf("clockText(%v) = %q, want %q", tc.sec, got, tc.want)
		}
	}
}

// TestRunStopsAtTheDecidingRound runs a synthetic map that ends 13-0 and then
// carries the post-match desk: the analysis must end at the deciding round and
// say so, instead of reporting the desk as four more rounds.
func TestRunStopsAtTheDecidingRound(t *testing.T) {
	hud := scoreHUD(append(scoreList(rounds.RegulationWinScore), [][2]int{
		{13, 0}, {13, 0}, {13, 0}, {13, 0},
	}...))
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != rounds.RegulationWinScore {
		t.Fatalf("rounds = %d, want %d", len(result.Rounds), rounds.RegulationWinScore)
	}
	last := result.Rounds[len(result.Rounds)-1]
	if last.ScoreAtk != 13 || last.ScoreDef != 0 || last.Winner != rounds.WinnerAtk {
		t.Errorf("last round = %+v, want the attacker's 13-0", last)
	}
	if result.StopReason != rounds.StopReasonScore {
		t.Errorf("StopReason = %q, want %q", result.StopReason, rounds.StopReasonScore)
	}
	if result.StoppedAtSec <= 0 {
		t.Errorf("StoppedAtSec = %v, want the deciding round's end", result.StoppedAtSec)
	}
	if !containsWarning(result.Warnings, "以降は試合外") {
		t.Errorf("warnings = %v, want a stop warning", result.Warnings)
	}
	if !containsWarning(result.Warnings, rounds.StopReasonScore) {
		t.Errorf("warnings = %v, want the stop reason %q", result.Warnings, rounds.StopReasonScore)
	}
	if result.Stats.FrameCount >= len(hud) {
		t.Errorf("FrameCount = %d, want fewer than the %d synthesized frames", result.Stats.FrameCount, len(hud))
	}

	loaded := loadBundle(t, result.BundleDir, testMetadata())
	if len(loaded.Rounds) != len(result.Rounds) {
		t.Errorf("bundle rounds = %d, want %d", len(loaded.Rounds), len(result.Rounds))
	}
	if want := int64(result.StoppedAtSec * 1000); loaded.DurationMs > want+1000 {
		t.Errorf("bundle durationMs = %d, want it to end near the stop %d", loaded.DurationMs, want)
	}
}

// TestRunStopsOnACloseMap checks that the stop is the 13th win and not the
// attacker's clean sweep: the desk after a 13-11 map is still cut.
func TestRunStopsOnACloseMap(t *testing.T) {
	scores := append(closeMapScores(), [2]int{13, 11}, [2]int{13, 11}, [2]int{13, 11})
	hud := scoreHUD(scores)
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 24 {
		t.Fatalf("rounds = %d, want the 24-round map", len(result.Rounds))
	}
	last := result.Rounds[len(result.Rounds)-1]
	if last.ScoreAtk != 13 || last.ScoreDef != 11 || last.Winner != rounds.WinnerAtk {
		t.Errorf("last round = %+v, want the attacker's 13-11", last)
	}
	if result.StopReason != rounds.StopReasonScore {
		t.Errorf("StopReason = %q, want %q", result.StopReason, rounds.StopReasonScore)
	}
	if !containsWarning(result.Warnings, "以降は試合外") {
		t.Errorf("warnings = %v, want a stop warning", result.Warnings)
	}
}

// insertUnreadable replaces the frames at index at with count unreadable ones,
// which is how a broadcast looks while a tactical timeout hides the HUD.
func insertUnreadable(hud []ocrFrame, at, count int) []ocrFrame {
	out := make([]ocrFrame, 0, len(hud)+count)
	out = append(out, hud[:at]...)
	for i := 0; i < count; i++ {
		out = append(out, unreadable())
	}
	return append(out, hud[at:]...)
}

// TestRunKeepsAnalyzingThroughATacticalTimeout is the measured regression: a
// 30-second timeout inside the map dropped the HUD for 30 frames at 1 fps, which
// the old 30-frame threshold took for the end of the match. The analysis must
// keep going and still see every round.
func TestRunKeepsAnalyzingThroughATacticalTimeout(t *testing.T) {
	// scoreHUD emits 14 frames per round after a three-frame pre-round.
	const framesPerRound = 14
	hud := insertUnreadable(scoreHUD(scoreList(6)), 3+framesPerRound, 2*BuyPhaseSeconds)
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 6 {
		t.Fatalf("rounds = %d, want the 6 rounds after the timeout", len(result.Rounds))
	}
	if result.StopReason != "" || result.StoppedAtSec != 0 {
		t.Errorf("stop = %q at %v, want no stop inside the map", result.StopReason, result.StoppedAtSec)
	}
	if result.Stats.FrameCount != len(hud) {
		t.Errorf("FrameCount = %d, want every one of the %d frames", result.Stats.FrameCount, len(hud))
	}
	if containsWarning(result.Warnings, "以降は試合外") {
		t.Errorf("warnings = %v, want no stop warning", result.Warnings)
	}
}

// TestRunStopsWhenTheHUDGoesAway checks the real post-match screen: the analysis
// keeps the last readable round and reports the outage as the reason, but only
// once the outage is longer than a timeout could last.
func TestRunStopsWhenTheHUDGoesAway(t *testing.T) {
	hud := scoreHUD(scoreList(4))
	readable := len(hud)
	// 2 FPS: the 90-second window is 180 frames, so 200 is past it.
	for i := 0; i < 2*rounds.DefaultHUDOutageFrames+20; i++ {
		hud = append(hud, unreadable())
	}
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 4 {
		t.Fatalf("rounds = %d, want the 4 readable rounds", len(result.Rounds))
	}
	if result.StopReason != rounds.StopReasonHUDMissing {
		t.Errorf("StopReason = %q, want %q", result.StopReason, rounds.StopReasonHUDMissing)
	}
	// The last readable frame is the fourth result frame at 2 FPS.
	if want := float64(readable-1) * 0.5; result.StoppedAtSec != want {
		t.Errorf("StoppedAtSec = %v, want the last readable frame %v", result.StoppedAtSec, want)
	}
	if !containsWarning(result.Warnings, "以降は試合外") || !containsWarning(result.Warnings, rounds.StopReasonHUDMissing) {
		t.Errorf("warnings = %v, want a hud-missing stop warning", result.Warnings)
	}
	if result.Stats.FrameCount >= len(hud) {
		t.Errorf("FrameCount = %d, want fewer than the %d synthesized frames", result.Stats.FrameCount, len(hud))
	}
}

// TestRunStopsOnAStalledScore covers the desk when the HUD stays readable: the
// score never moves after 5-0, so the trailing rounds are dropped even though
// the match never reached the regulation score.
func TestRunStopsOnAStalledScore(t *testing.T) {
	scores := scoreList(5)
	for i := 0; i < rounds.DefaultStalledRounds; i++ {
		scores = append(scores, [2]int{5, 0})
	}
	var hud []ocrFrame
	add := func(count int, frame ocrFrame) {
		for i := 0; i < count; i++ {
			hud = append(hud, frame)
		}
	}
	add(3, good("0:00", "0", "0"))
	atk, def := 0, 0
	for i, score := range scores {
		atkText, defText := strconv.Itoa(atk), strconv.Itoa(def)
		add(4, good("0:30", atkText, defText))
		live := 3
		if i >= len(scores)-rounds.DefaultStalledRounds {
			live += 2 * (int(rounds.DefaultStalledMinSeconds) + 10)
		}
		add(live, good("1:40", atkText, defText))
		add(1, good("0:03", atkText, defText))
		add(1, good("0:02", atkText, defText))
		add(1, good("0:01", atkText, defText))
		add(1, good("0:00", atkText, defText))
		atk, def = score[0], score[1]
		add(3, good("0:00", strconv.Itoa(atk), strconv.Itoa(def)))
	}
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 5 {
		t.Fatalf("rounds = %d, want the 5 scored rounds", len(result.Rounds))
	}
	if result.StopReason != rounds.StopReasonStalled {
		t.Errorf("StopReason = %q, want %q", result.StopReason, rounds.StopReasonStalled)
	}
	if result.StoppedAtSec <= 0 {
		t.Errorf("StoppedAtSec = %v, want the last scored round's end", result.StoppedAtSec)
	}
	if !containsWarning(result.Warnings, "以降は試合外") || !containsWarning(result.Warnings, rounds.StopReasonStalled) {
		t.Errorf("warnings = %v, want a stalled stop warning", result.Warnings)
	}
	if result.Stats.FrameCount >= len(hud) {
		t.Errorf("FrameCount = %d, want fewer than the %d synthesized frames", result.Stats.FrameCount, len(hud))
	}
}

// TestRunWithoutAGameEndKeepsEveryRound is the regression guard for a normal
// range: no stop fields and no stop warning when the match runs to the range's
// end.
func TestRunWithoutAGameEndKeepsEveryRound(t *testing.T) {
	hud := twoRoundHUD()
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != 2 {
		t.Fatalf("rounds = %d, want 2", len(result.Rounds))
	}
	if result.StopReason != "" || result.StoppedAtSec != 0 {
		t.Errorf("stop = %q at %v, want no stop", result.StopReason, result.StoppedAtSec)
	}
	if containsWarning(result.Warnings, "以降は試合外") {
		t.Errorf("warnings = %v, want no stop warning", result.Warnings)
	}
	if result.Stats.FrameCount != len(hud) {
		t.Errorf("FrameCount = %d, want %d", result.Stats.FrameCount, len(hud))
	}
}

// TestRunReportsTheStopOnTheVODClock checks that both the field and the warning
// use the VOD clock the caller selected the range with, not the range offset.
func TestRunReportsTheStopOnTheVODClock(t *testing.T) {
	hud := scoreHUD(append(scoreList(rounds.RegulationWinScore), [][2]int{{13, 0}, {13, 0}}...))
	opts := testOptions(t, hud, &scriptedDetector{fixed: testCandidates()})
	opts.StartSec = 600
	opts.EndSec = 600 + float64(len(hud))*0.5

	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Rounds) != rounds.RegulationWinScore {
		t.Fatalf("rounds = %d, want %d", len(result.Rounds), rounds.RegulationWinScore)
	}
	if result.StoppedAtSec <= 600 {
		t.Errorf("StoppedAtSec = %v, want the VOD clock past the 600 s range start", result.StoppedAtSec)
	}
	if want := clockText(result.StoppedAtSec); !containsWarning(result.Warnings, want+" 以降は試合外") {
		t.Errorf("warnings = %v, want the %q clock", result.Warnings, want)
	}
}

package vodpipeline

// Stopping the analysis at the end of the match.
//
// A VLR clip range that comes from the next-map hint can run to the next map's
// start, which carries the analyst desk after the map. The desk looks like a
// long run of rounds without a score result, so it inflates the round count,
// spends the analysis time on frames that are not a match and stretches the
// bundle's duration. The sampler feeds a rounds.Guard while the frames are read;
// Run then trims the observations, the estimated rounds and the analyzed frames
// to the last moment that belongs to the match, so every consumer sees the
// match and nothing after it.
//
// The trim is never silent: a stop that removes observations or rounds is
// reported through Result.StoppedAtSec, Result.StopReason and a warning that
// names the time, because a caller that sees fewer rounds must be able to tell
// that the analysis ended on purpose.

import (
	"errors"
	"fmt"
	"math"

	"github.com/sitne/vlreplay/internal/rounds"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// errGameEnd ends a frame walk at the end of the match. observingSource turns it
// into a normal end, so Analyze keeps the frames it has already read instead of
// failing the window.
var errGameEnd = errors.New("vodpipeline: end of the match")

// stopReportingSlackSec is how far the requested range must continue past the
// stop before it counts as a cut. A range that ends at the same moment as the
// match would otherwise warn on every map, because the last sampled frame is one
// frame interval before Options.EndSec.
const stopReportingSlackSec = 1.0

// earlyStop returns the guard's decision in the form EndOfGame accepts.
func (h *hudSampler) earlyStop() *rounds.Stop {
	if h == nil || h.guard == nil {
		return nil
	}
	stop, ok := h.guard.Stopped()
	if !ok {
		return nil
	}
	return &stop
}

// gameEnded reports whether the guard ended the analysis; a later window can
// only contain the post-match desk.
func (h *hudSampler) gameEnded() bool {
	if h == nil || h.guard == nil {
		return false
	}
	_, stopped := h.guard.Stopped()
	return stopped
}

// lastObservationMs is the end of the observation timeline before any trim.
func (h *hudSampler) lastObservationMs() int64 {
	if h == nil || len(h.observations) == 0 {
		return 0
	}
	return h.observations[len(h.observations)-1].TMs
}

// trim drops every observation after the end of the match. Observations are in
// time order, so the first late one ends the walk.
func (h *hudSampler) trim(tMs int64) {
	if h == nil {
		return
	}
	kept := h.observations[:0]
	for _, observation := range h.observations {
		if observation.TMs > tMs {
			break
		}
		kept = append(kept, observation)
	}
	h.observations = kept
}

// estimateToStop drops the observations after the end of the match and
// re-estimates the rounds from what remains, so the last real round ends at the
// stop instead of at the desk: the trailing rounds start exactly at the stop, and
// a boundary at the last observation produces no extra round.
//
// A score stop is not re-estimated here: the observation that confirms the
// deciding score comes after the score change, so trimming the observations to
// the change would erase the confirmation and the deciding round's score. That
// stop already ends the frame stream at the confirming frame, so the estimate
// from the full stream is the one to keep.
func estimateToStop(sampler *hudSampler, stop rounds.Stop, voteWindow int) ([]rounds.Round, error) {
	sampler.trim(stop.TMs)
	estimated, err := rounds.Estimate(sampler.observations, rounds.Options{VoteWindow: voteWindow})
	if err != nil {
		return nil, fmt.Errorf("vodpipeline: estimate rounds: %w", err)
	}
	return estimated, nil
}

// framesThrough keeps the analyzed frames up to and including tMs. Frames are in
// time order.
func framesThrough(frames []vodanalyze.Frame, tMs int64) []vodanalyze.Frame {
	kept := frames[:0]
	for i := range frames {
		if frames[i].TMs > tMs {
			break
		}
		kept = append(kept, frames[i])
	}
	return kept
}

// stopCuts reports whether the stop removed something the caller would notice:
// observations after it were dropped, or the requested range continues past it.
func stopCuts(stop rounds.Stop, dataEndMs int64, startSec, endSec float64) bool {
	if stop.TMs < dataEndMs {
		return true
	}
	return stoppedAtSec(startSec, stop)+stopReportingSlackSec < endSec
}

// stopWarning is the human-readable warning a cut produces. The time is on the
// VOD clock, which is the clock the caller selected the range with.
func stopWarning(stop rounds.Stop, startSec float64) string {
	return fmt.Sprintf("%s 以降は試合外と判断して打ち切りました（理由: %s）",
		clockText(stoppedAtSec(startSec, stop)), stop.Reason)
}

// stoppedAtSec places the stop on the VOD clock.
func stoppedAtSec(startSec float64, stop rounds.Stop) float64 {
	return startSec + float64(stop.TMs)/1000
}

// clockText formats seconds as m:ss or h:mm:ss, the way the CLI writes VOD
// times.
func clockText(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		sec = 0
	}
	total := int64(math.Round(sec))
	hours := total / 3600
	minutes := total % 3600 / 60
	seconds := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%02d:%02d", minutes, seconds)
}

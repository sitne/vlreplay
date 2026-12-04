// Package rounds estimates round boundaries from a time-ordered stream of HUD
// observations.
//
// It is the stage after internal/hudocr: a caller reads the round timer, the two
// sides of the score and the buy-phase flag for each sampled frame, and feeds
// them as Observation values. The package deliberately does not import hudocr
// (or any model), so it runs without CGO, a network or a GPU and is tested with
// synthetic series.
//
// # Signals
//
// Three signals are combined:
//
//   - BuyPhase rising edges. A buy phase starts once per round and is the
//     strongest start signal. When a rising edge was observed, buy edges alone
//     decide the boundaries and timer resets are ignored, because the HUD timer
//     also restarts when the barriers drop.
//   - Timer resets. A confirmed increase, including 0:00 to a positive
//     countdown, is a round-start candidate. Resets are used only when no buy
//     rising edge was observed.
//   - Score increases. ScoreAtk+ScoreDef can only increase, and the side that
//     increased is the winner. A score increase is definitive evidence that a
//     round ended. When a start signal is missing, the score increase itself
//     becomes a boundary candidate with a lower confidence, so two rounds are
//     not silently merged.
//
// Every field passes through a majority vote over the last VoteWindow observed
// samples. A value is adopted only after it is both the most frequent value in
// the window and the latest sample; a single misread can never meet that
// condition in a three-sample window. Agreement between values, not OCR
// confidence, decides the value.
//
// # Output
//
// Rounds are contiguous: a round's EndMs is the next round's StartMs, or the
// last observation time for the final round. Winner and ScoreAtk/ScoreDef come
// from the score increase inside the round. Number is the completed round
// number when the result is known (ScoreAtk+ScoreDef), otherwise one past the
// previous round. A score jump larger than one means rounds were missed; the
// jump is returned as one segment with a lower confidence instead of being
// expanded into invented rounds.
//
// Confidence is a heuristic strength in [0,1], not a calibrated probability.
// It is the weaker of the start-boundary evidence and the result evidence, so
// a round with a buy-phase start but an unobserved result is reported as
// uncertain rather than silently filled in.
//
// The package assumes observations are sampled densely enough that a displayed
// number repeats in the vote window; the VOD pipeline's default 2 FPS gives
// each displayed timer second two samples.
package rounds

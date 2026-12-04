// Package vodpipeline turns one VOD range into a replay bundle.
//
// It is the wiring stage of the VOD pipeline: it runs frame extraction, HUD
// OCR, minimap tracking and round estimation in one pass and hands the result
// to internal/vodreplay, which writes the bundle directory.
//
//	tools are resolved        internal/vod.EnsureTools
//	frames are extracted      internal/vod.ExtractFrames
//	frames are OCR'd          internal/hudocr (timer, score, buy phase)
//	frames are analyzed       internal/vodanalyze.Analyze (minimap + tracking)
//	rounds are estimated      internal/rounds.Estimate
//	bundle is written         internal/vodreplay.Build
//
// # Injection
//
// Options carries three seams so the pipeline never needs a VOD or a network in
// a test:
//
//   - Source supplies frames. When it is nil, Run calls vod.EnsureTools and
//     vod.ExtractFrames itself and decodes the extracted files.
//   - Detector (with Transform) replaces the minimap detector. When it is nil,
//     vodanalyze aligns the minimap and builds a minimap.ClassicalDetector from
//     the map image, agent icons and agent lists in Options.
//   - OCR replaces the HUD reader. When it is nil, Run opens hudocr.Reader,
//     which downloads the pinned model and ONNX Runtime on first use.
//
// # Progress
//
// Options.Progress observes the run without changing it: the StageTools,
// StageExtract, StageOCR, StageDetect, StageRounds and StageWrite constants are
// the stages it reports, in execution order. StageOCR and StageDetect are
// reported once per analyzed frame, StageExtract in percent units (the
// extraction itself only publishes a fraction) and the other stages as
// done/total pairs. When a caller injects Source the frame total is estimated
// from the range and FPS, and a zero total means unknown. The callback can run
// on the extraction's scanner goroutine, so it must be safe for concurrent use.
//
// # HUD signals
//
// One frame yields up to three OCR reads: the round timer, the left score and
// the right score. A read that errors or fails hudocr.Interpret is dropped; a
// frame where every read failed is counted in Stats.OCRFailures and produces a
// timestamp-only observation, which internal/rounds cannot use but which keeps
// the timeline's end intact. A run longer than
// Options.MaxConsecutiveOCRFailures is reported as a warning; a run of
// rounds.DefaultHUDOutageFrames ends the analysis at the last readable frame,
// because a HUD that is gone for that long does not come back inside the match.
//
// internal/hudocr has no buy-phase field, so the buy-phase flag
// rounds.Observation carries is inferred from the timer: a timer reset from
// near zero into the 0:30..0:00 window starts the buy phase, and any reading
// above 0:30 (the 1:40 live countdown) ends it. A frame whose timer could not
// be read keeps the last known phase instead of inventing a false edge. The
// inference is a heuristic: it sees the buy countdown, not a HUD banner.
//
// The left score is fed as the attacker score and the right score as the
// defender score. Which team is on which side is not recoverable from the HUD
// alone, so a caller that knows the sides must post-process the rounds it gets
// back (internal/vodreplay already emits a constant attacker start team for the
// same reason).
//
// # Failure policy
//
// Tool resolution, an empty frame set, minimap alignment and an empty round
// estimation are errors. A partial result — some rounds without an observed
// score, low-confidence boundaries, buy timing that vodreplay has to estimate —
// is a warning: the bundle is still written and the warnings are returned in
// Result.Warnings.
package vodpipeline

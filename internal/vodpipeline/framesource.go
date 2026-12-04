package vodpipeline

import (
	"github.com/sitne/vlreplay/internal/vod"
	"github.com/sitne/vlreplay/internal/vodanalyze"
)

// frameSourceFor times one window's extracted frames on the range the caller
// asked for. A stream copy can only cut on a keyframe before the window, so the
// file can start earlier than the window; without the offset every round
// boundary would move with it.
func frameSourceFor(result *vod.Result, startSec, fps float64) vodanalyze.FrameSource {
	return vodanalyze.NewFileSourceAt(result.Files, fps,
		vod.ActualStartOffsetMs(result.ActualStartSec, startSec))
}

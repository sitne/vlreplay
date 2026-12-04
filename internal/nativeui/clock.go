package nativeui

import (
	"time"

	"github.com/sitne/vlreplay/internal/viewer"
)

// playbackSpeedLabels are the WebView timeline's playback speeds.
var playbackSpeedLabels = viewer.SpeedLabels

// parseSpeedLabel turns a playback speed label into its rate.
func parseSpeedLabel(label string) (float64, bool) {
	return viewer.ParseSpeedLabel(label)
}

// playbackClock wraps viewer.Clock so internal/nativeui keeps its unexported
// method names while sharing the exact playback clock core with internal/viewer.
type playbackClock struct {
	viewer.Clock
}

func (c *playbackClock) playbackSpeed() float64          { return c.PlaybackSpeed() }
func (c *playbackClock) setSpeed(s float64, t time.Time) { c.SetSpeed(s, t) }
func (c *playbackClock) setDuration(d float64)           { c.SetDuration(d) }
func (c *playbackClock) isPlaying() bool                 { return c.IsPlaying() }
func (c *playbackClock) at(now time.Time) float64        { return c.At(now) }
func (c *playbackClock) advance(now time.Time) float64   { return c.Advance(now) }
func (c *playbackClock) play(now time.Time)              { c.Play(now) }
func (c *playbackClock) pause(now time.Time)             { c.Pause(now) }
func (c *playbackClock) toggle(now time.Time)            { c.Toggle(now) }
func (c *playbackClock) seek(tMs float64, now time.Time) { c.Seek(tMs, now) }

func clampF(v, lo, hi float64) float64 {
	if hi > lo && v > hi {
		v = hi
	}
	if v < lo {
		v = lo
	}
	return v
}

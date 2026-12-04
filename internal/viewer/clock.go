// Package viewer holds the headless, UI-framework-independent viewer core for
// vlreplay: playback clock, map viewport/projection math, display layer flags,
// and camera/board state shared across Native UI (MyGo), Web/WASM UI, and the
// upcoming standalone tactical strat board.
package viewer

import (
	"strconv"
	"strings"
	"time"
)

// SpeedLabels are the supported playback speed labels shared by Native and Web UI.
var SpeedLabels = []string{"0.25x", "0.5x", "1x", "1.5x", "2x", "4x"}

// ParseSpeedLabel parses a speed label such as "1.5x" into its multiplier.
func ParseSpeedLabel(label string) (float64, bool) {
	value := strings.TrimSuffix(strings.TrimSpace(label), "x")
	speed, err := strconv.ParseFloat(value, 64)
	if err != nil || speed <= 0 {
		return 0, false
	}
	return speed, true
}

// Clock is a wall-clock-anchored playback timeline in milliseconds.
type Clock struct {
	playing    bool
	tMs        float64
	durationMs float64
	baseT      float64
	baseWall   time.Time
	speed      float64
}

// PlaybackSpeed returns the current playback multiplier, defaulting to 1x.
func (c *Clock) PlaybackSpeed() float64 {
	if c.speed <= 0 {
		return 1
	}
	return c.speed
}

// SetSpeed changes the playback rate while preserving the current timeline position.
func (c *Clock) SetSpeed(speed float64, now time.Time) {
	if speed <= 0 {
		speed = 1
	}
	if c.playing {
		c.tMs = c.At(now)
		c.baseT = c.tMs
		c.baseWall = now
	}
	c.speed = speed
}

// Duration returns the configured timeline length in milliseconds.
func (c *Clock) Duration() float64 { return c.durationMs }

// SetDuration sets the timeline length and clamps the current position into it.
func (c *Clock) SetDuration(durationMs float64) {
	c.durationMs = durationMs
	c.tMs = clampF(c.tMs, 0, durationMs)
	c.baseT = c.tMs
	c.baseWall = time.Time{}
}

// IsPlaying reports whether the clock is currently advancing.
func (c *Clock) IsPlaying() bool { return c.playing }

// T returns the position as of the last Advance, Seek, or Pause.
func (c *Clock) T() float64 { return c.tMs }

// At returns the timeline position at wall time now without mutating state.
func (c *Clock) At(now time.Time) float64 {
	if !c.playing {
		return c.tMs
	}
	if c.baseWall.IsZero() {
		return c.baseT
	}
	t := c.baseT + float64(now.Sub(c.baseWall))/float64(time.Millisecond)*c.PlaybackSpeed()
	if c.durationMs > 0 && t > c.durationMs {
		t = c.durationMs
	}
	if t < 0 {
		t = 0
	}
	return t
}

// Advance updates T to wall time now and automatically pauses at the end.
func (c *Clock) Advance(now time.Time) float64 {
	c.tMs = c.At(now)
	if c.durationMs > 0 && c.tMs >= c.durationMs {
		c.tMs = c.durationMs
		c.playing = false
	}
	return c.tMs
}

// Play starts playback from the current position, wrapping to 0 if at the end.
func (c *Clock) Play(now time.Time) {
	if c.durationMs > 0 && c.tMs >= c.durationMs {
		c.tMs = 0
	}
	c.baseT = c.tMs
	c.baseWall = now
	c.playing = true
}

// Pause freezes playback at wall time now.
func (c *Clock) Pause(now time.Time) {
	c.tMs = c.At(now)
	c.playing = false
}

// Toggle flips between playing and paused at wall time now.
func (c *Clock) Toggle(now time.Time) {
	if c.playing {
		c.Pause(now)
		return
	}
	c.Play(now)
}

// Seek moves to tMs clamped to [0, durationMs] while preserving playing state.
func (c *Clock) Seek(tMs float64, now time.Time) {
	c.tMs = clampF(tMs, 0, c.durationMs)
	c.baseT = c.tMs
	c.baseWall = now
}

func clampF(v, lo, hi float64) float64 {
	if hi > lo && v > hi {
		v = hi
	}
	if v < lo {
		v = lo
	}
	return v
}

package nativeui

import (
	"testing"
	"time"
)

func testTime(ms int) time.Time {
	return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC).Add(time.Duration(ms) * time.Millisecond)
}

func TestPlaybackClockPlayAdvances(t *testing.T) {
	var c playbackClock
	c.setDuration(100_000)
	if got := c.advance(testTime(0)); got != 0 {
		t.Fatalf("paused at 0: advance = %v, want 0", got)
	}
	c.play(testTime(0))
	if !c.isPlaying() {
		t.Fatal("play did not start the clock")
	}
	if got := c.advance(testTime(2500)); got != 2500 {
		t.Fatalf("advance after 2.5 s = %v, want 2500", got)
	}
	// A window that was covered catches up from the wall clock, not from the
	// last frame: four seconds later the time is the elapsed time.
	if got := c.advance(testTime(4000)); got != 4000 {
		t.Fatalf("advance after 4 s = %v, want 4000", got)
	}
}

func TestPlaybackClockPauseAndToggle(t *testing.T) {
	var c playbackClock
	c.setDuration(100_000)
	c.play(testTime(1000))
	c.advance(testTime(3000)) // t = 2000
	c.pause(testTime(4000))   // t = 3000
	if c.isPlaying() {
		t.Fatal("pause left the clock playing")
	}
	if got := c.T(); got != 3000 {
		t.Fatalf("paused at %v, want 3000", got)
	}
	if got := c.advance(testTime(60_000)); got != 3000 {
		t.Fatalf("a paused clock advanced to %v, want 3000", got)
	}
	c.toggle(testTime(90_000))
	if !c.isPlaying() {
		t.Fatal("toggle did not resume")
	}
	if got := c.advance(testTime(91_000)); got != 4000 {
		t.Fatalf("resumed clock advanced to %v, want 4000", got)
	}
}

func TestPlaybackClockStopsAtEnd(t *testing.T) {
	var c playbackClock
	c.setDuration(10_000)
	c.play(testTime(0))
	if got := c.advance(testTime(12_000)); got != 10_000 {
		t.Fatalf("advance past the end = %v, want 10000", got)
	}
	if c.isPlaying() {
		t.Fatal("clock still playing at the end")
	}
	// Play at the end starts over.
	c.play(testTime(13_000))
	if got := c.advance(testTime(13_500)); got != 500 {
		t.Fatalf("replay from the end advanced to %v, want 500", got)
	}
}

func TestPlaybackClockSeek(t *testing.T) {
	var c playbackClock
	c.setDuration(100_000)
	c.play(testTime(0))
	c.advance(testTime(1000))
	c.seek(50_000, testTime(2000))
	if got := c.T(); got != 50_000 {
		t.Fatalf("seek to 50 s: T = %v", got)
	}
	if got := c.advance(testTime(3000)); got != 51_000 {
		t.Fatalf("playback after seek = %v, want 51000", got)
	}
	// Seek clamps to the replay.
	c.seek(-500, testTime(4000))
	if got := c.T(); got != 0 {
		t.Fatalf("seek below zero: T = %v, want 0", got)
	}
	c.seek(500_000, testTime(5000))
	if got := c.T(); got != 100_000 {
		t.Fatalf("seek past the end: T = %v, want 100000", got)
	}
}

func TestPlaybackClockSeekKeepsPlayState(t *testing.T) {
	var c playbackClock
	c.setDuration(100_000)
	c.seek(20_000, testTime(0))
	if c.isPlaying() {
		t.Fatal("seek started playback")
	}
	c.play(testTime(0))
	c.seek(20_000, testTime(1000))
	if !c.isPlaying() {
		t.Fatal("seek paused playback")
	}
	if got := c.advance(testTime(2000)); got != 21_000 {
		t.Fatalf("after seek while playing: %v, want 21000", got)
	}
}
